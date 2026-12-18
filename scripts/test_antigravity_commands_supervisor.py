"""Opt-in native-command catalog and exact prompt forwarding through a supervisor."""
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
class AntigravityCommandsSupervisorTests(unittest.TestCase):
    def test_catalog_does_not_send_and_explicit_prompt_reaches_native_session(self):
        with temp_supervisor_dir(prefix="modex-agy-commands-") as directory:
            root = Path(directory)
            workspace, state = root / "workspace", root / "state"
            workspace.mkdir()
            capture = workspace / "native-prompts.jsonl"
            source = FIXTURE.replace('        if kind == "agy":\n            if method == "session/prompt":',
                '        if kind == "agy":\n'
                '            if method in ("session/new", "session/load"):\n'
                '                print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{'
                '"sessionId":"agy-native","update":{"sessionUpdate":"available_commands_update",'
                '"availableCommands":[{"name":"plan","description":"Plan first"}]}}}), flush=True)\n'
                '            if method == "session/prompt":')
            source = source.replace('                if text == "sync-prompt-with-approval":',
                f'                with open({str(capture)!r}, "a") as log: log.write(json.dumps(text) + "\\n")\n'
                '                if text.startswith("/plan "):\n'
                '                    text_update("agent", "COMMAND_RECEIVED")\n'
                '                    print(json.dumps({"jsonrpc":"2.0","id":request["id"],"result":{"stopReason":"end_turn"}}), flush=True)\n'
                '                    continue\n'
                '                if text == "sync-prompt-with-approval":')
            for name in ("codex", "agy"):
                binary = root / name
                binary.write_text(f"#!{sys.executable}\n{source}")
                binary.chmod(0o700)
            host = str(Path(HOST).resolve())
            control = [host, "--state-dir", str(state)]
            client = None
            try:
                started = subprocess.run(control + ["--background", "--workspace", str(workspace), "--codex", str(root / "codex"), "--agy", str(root / "agy")], capture_output=True, timeout=30)
                self.assertEqual(started.returncode, 0)
                client = AttachedRPC(host, state, workspace)
                self.assertIn("antigravity_commands", client.capabilities)
                thread = client.call("threads/start", {"agent":"antigravity", "workspace":str(workspace)})["thread"]["id"]
                target = {"thread_id":thread, "workspace":str(workspace)}
                for _ in range(2):
                    catalog = client.call("threads/commands", target)
                    self.assertEqual(catalog, {"thread_id":thread,"available":True,"commands":[{"name":"plan","description":"Plan first"}]})
                self.assertFalse(capture.exists(), "Opening catalog sent a prompt")
                text = "/plan Keep this exact draft\nsecond line"
                client.call("turn/start", dict(target, text=text))
                deadline = time.monotonic() + 8
                completed = False
                while time.monotonic() < deadline:
                    frame = client.events.popleft() if client.events else client.receive(deadline)
                    if frame.get("event") == "turn/completed":
                        completed = True
                        break
                self.assertTrue(completed)
                self.assertEqual([json.loads(line) for line in capture.read_text().splitlines()], [text])
            finally:
                if client:
                    client.close()
                self.assertEqual(stop_supervisor(control, state, timeout=10).returncode, 0)
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())


if __name__ == "__main__":
    unittest.main()
