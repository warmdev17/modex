"""Opt-in native AGY metadata adoption/recovery in an isolated supervisor."""
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import unittest

if str(Path(__file__).resolve().parent) not in sys.path:
    sys.path.insert(0, str(Path(__file__).resolve().parent))

from live_supervisor_smoke import AttachedRPC, stop_supervisor, temp_supervisor_dir
from test_shared_agent_supervisor import FIXTURE


HOST = os.environ.get("MODEX_HOST_BINARY")


@unittest.skipUnless(HOST and os.name == "posix", "requires a built Unix host")
class AntigravityDiscoverySupervisorTests(unittest.TestCase):
    def test_discovery_keeps_native_identity_and_saved_rows_after_failure(self):
        with temp_supervisor_dir(prefix="modex-native-discovery-") as directory:
            root = Path(directory)
            workspace, other, state = root / "workspace", root / "other", root / "state"
            workspace.mkdir()
            other.mkdir()
            marker, stall, log = root / "fail-list", root / "stall-list", root / "requests.jsonl"
            source = FIXTURE.replace('request = json.loads(line)\n',
                'request = json.loads(line)\n'
                f'        if kind == "agy":\n'
                f'            with open({str(log)!r}, "a") as capture:\n'
                '                capture.write(json.dumps({"method": request.get("method")}) + "\\n")\n'
                f'        while kind == "agy" and request.get("method") == "session/list" and Path({str(stall)!r}).exists():\n'
                '            time.sleep(.02)\n'
                f'        if kind == "agy" and request.get("method") == "session/list" and Path({str(marker)!r}).exists():\n'
                '            print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "error": {"code": -32603, "message": "private fixture error"}}), flush=True)\n'
                '            continue\n')
            sessions = [{"sessionId": "agy-native", "cwd": str(workspace), "title": "Native project chat"},
                        {"sessionId": "agy-other", "cwd": str(other), "title": "Other native chat"}]
            source = source.replace('"session/new": {"sessionId": "agy-native"}',
                                    '"session/new": {"sessionId": "agy-empty"}')
            source = source.replace('"session/list": {"sessions": [{"sessionId": "agy-native", "cwd": workspace}]}',
                                    '"session/list": ' + repr({"sessions": sessions}))
            source = source.replace('if method == "session/load" and edit_record.exists():',
                                    'if method == "session/load":\n'
                                    '                    text_update("user", "Existing native prompt")\n'
                                    '                    text_update("agent", "Existing native answer")\n'
                                    '                if method == "session/load" and edit_record.exists():')
            compile(source, "discovery-runtime-fixture", "exec")
            for name in ("codex", "agy"):
                binary = root / name
                binary.write_text(f"#!{sys.executable}\n{source}")
                binary.chmod(0o700)
            host = str(Path(HOST).resolve())
            control = [host, "--state-dir", str(state)]
            launch = control + ["--background", "--workspace", str(workspace),
                                "--codex", str(root / "codex"), "--agy", str(root / "agy")]
            client = None

            def start():
                self.assertEqual(subprocess.run(launch, capture_output=True, timeout=30).returncode, 0)
                return AttachedRPC(host, state, workspace)

            def stop():
                self.assertEqual(stop_supervisor(control, state, timeout=10).returncode, 0)
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())

            def list_native(**params):
                return client.call("threads/list", dict(agent="antigravity", limit=100, **params))

            def requests():
                return [json.loads(line)["method"] for line in log.read_text().splitlines()] if log.exists() else []

            try:
                client = start()
                # Wait for initial startup discovery to reach session/list before testing warm cache hit.
                deadline = time.monotonic() + 3
                while requests().count("session/list") == 0 and time.monotonic() < deadline:
                    time.sleep(.02)
                scoped = list_native(workspace=str(workspace))
                self.assertEqual([row["cwd"] for row in scoped["data"]], [str(workspace)])
                native = scoped["data"][0]["id"]
                self.assertTrue(native.startswith("agy:") and native != "agy:agy-native")
                self.assertEqual(scoped["data"][0]["name"], "Native project chat")
                self.assertNotIn("session/load", requests())
                self.assertNotIn("session/prompt", requests())
                empty = client.call("threads/start", {"agent": "antigravity", "workspace": str(workspace)})["thread"]["id"]
                page = list_native(all_workspaces=True)
                all_ids = {row["id"] for row in page["data"]}
                self.assertEqual(len(all_ids), 3)
                self.assertIn(native, all_ids)
                self.assertIn(empty, all_ids)
                self.assertEqual({row["cwd"] for row in page["data"]}, {str(workspace), str(other)})
                before_warm = requests().count("session/list")
                self.assertEqual({row["id"] for row in list_native(all_workspaces=True)["data"]}, all_ids)
                self.assertEqual(requests().count("session/list"), before_warm)
                client.close()
                client = None
                stop()
                marker.touch()
                client = start()
                cached = list_native(all_workspaces=True)
                self.assertEqual(cached["discovery_warning"], "antigravity_unavailable")
                self.assertEqual({row["id"] for row in cached["data"]}, all_ids)
                self.assertNotIn("session/load", requests())
                self.assertNotIn("session/prompt", requests())
                client.close()
                client = None
                stop()
                marker.unlink()
                stall.touch()
                before = requests().count("session/list")
                client = start()
                deadline = time.monotonic() + 3
                while requests().count("session/list") == before and time.monotonic() < deadline:
                    time.sleep(.02)
                self.assertGreater(requests().count("session/list"), before)
                client.sequence += 1
                discovery = client.sequence
                client.send({"id": discovery, "method": "threads/list", "params": {"agent": "antigravity", "all_workspaces": True}})
                client.sequence += 1
                codex_request = client.sequence
                client.send({"id": codex_request, "method": "threads/list", "params": {"agent": "codex"}})
                deadline = time.monotonic() + 3
                while True:
                    frame = client.receive(deadline)
                    if frame.get("id") == codex_request:
                        self.assertIn("result", frame, "Codex list failed during native discovery")
                        break
                    self.assertNotEqual(frame.get("id"), discovery, "Native discovery returned while stalled")
                    client.events.append(frame)
                stall.unlink()
                deadline = time.monotonic() + 5
                while True:
                    frame = client.receive(deadline)
                    if frame.get("id") == discovery:
                        self.assertIn("result", frame, "Native discovery did not finish after release")
                        self.assertNotIn("discovery_warning", frame["result"])
                        break
                    client.events.append(frame)
                client.call("threads/resume", {"thread_id": native, "workspace": str(workspace)})
                history = client.call("threads/read", {"thread_id": native, "workspace": str(workspace), "include_turns": True, "limit": 20})
                self.assertEqual([row["text"] for row in history["messages"]], ["Existing native prompt", "Existing native answer"])
                self.assertNotIn("session/prompt", requests())
                client.close()
                client = None
                stop()
                client = start()
                self.assertEqual({row["id"] for row in list_native(all_workspaces=True)["data"]}, all_ids)
                reloaded = client.call("threads/read", {"thread_id": native, "workspace": str(workspace), "include_turns": True, "limit": 20})
                self.assertEqual([row["text"] for row in reloaded["messages"]], ["Existing native prompt", "Existing native answer"])
                self.assertNotIn("session/prompt", requests())
            finally:
                stall.unlink(missing_ok=True)
                if client:
                    client.close()
                stop()
