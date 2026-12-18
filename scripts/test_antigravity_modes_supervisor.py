"""Opt-in AGY mode acknowledgement/recovery through an isolated host journal."""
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
AGY = os.environ.get("MODEX_AGY")

MODE_FIXTURE = r'''
import json
from pathlib import Path
import sys

root = Path.cwd()
mode = "default"
if "models" in sys.argv:
    print("fixture-model\tFixture model")
    sys.exit(0)

def options():
    return [{"id": "mode", "category": "mode", "name": "Mode", "type": "select",
             "currentValue": mode, "options": [
                 {"value": value, "name": value, "description": "Native " + value}
                 for value in ("default", "accept-edits", "auto", "plan")]}]

def notify(update):
    print(json.dumps({"jsonrpc": "2.0", "method": "session/update",
                      "params": {"sessionId": "agy-native", "update": update}}), flush=True)

for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    method, params = request.get("method"), request.get("params", {})
    with (root / "mode-requests.jsonl").open("a") as log:
        log.write(json.dumps({"method": method, "value": params.get("value")}) + "\n")
    if method == "session/set_config_option":
        value = params.get("value")
        if value not in ("default", "accept-edits", "auto", "plan") or (root / "reject-plan").exists() and value == "plan":
            print(json.dumps({"jsonrpc": "2.0", "id": request["id"],
                              "error": {"code": -32602, "message": "Rejected mode fixture"}}), flush=True)
            continue
        mode = value
        notify({"sessionUpdate": "current_mode_update", "currentModeId": mode})
        notify({"sessionUpdate": "config_option_update", "configOptions": options()})
    result = {
        "initialize": {"protocolVersion": 1, "agentInfo": {
            "name": "Antigravity ACP Server", "version": "1.5.17"},
            "agentCapabilities": {"loadSession": True, "sessionCapabilities": {"list": {}}}},
        "session/new": {"sessionId": "agy-native", "configOptions": options()},
        "session/list": {"sessions": [{"sessionId": "agy-native", "cwd": str(root)}]},
        "session/load": {"configOptions": options()},
        "session/set_config_option": {"configOptions": options()},
        "session/prompt": {"stopReason": "end_turn"},
    }.get(method, {})
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
'''


@unittest.skipUnless(HOST and os.name == "posix", "requires a built Unix modex-host")
class AntigravityModeSupervisorTests(unittest.TestCase):
    def test_restore_failure_can_refresh_and_recover_without_replay(self):
        with temp_supervisor_dir(prefix="modex-agy-modes-") as directory:
            root = Path(directory)
            workspace, state = root / "workspace", root / "state"
            workspace.mkdir()
            for name, source in (("codex", FIXTURE), ("agy", MODE_FIXTURE)):
                binary = root / name
                binary.write_text(f"#!{sys.executable}\n{source}")
                binary.chmod(0o700)
            control = [str(Path(HOST).resolve()), "--state-dir", str(state)]
            launch = control + ["--background", "--workspace", str(workspace),
                                "--codex", str(root / "codex"), "--agy", str(root / "agy")]
            client = None

            def start():
                launched = subprocess.run(launch, capture_output=True, timeout=30)
                self.assertEqual(launched.returncode, 0, "isolated mode host did not start")
                return AttachedRPC(control[0], state, workspace)

            def stop():
                self.assertEqual(stop_supervisor(control, state, timeout=10).returncode, 0)
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())

            def calls(method):
                return [json.loads(line) for line in (workspace / "mode-requests.jsonl").read_text().splitlines()
                        if json.loads(line)["method"] == method]

            def current(snapshot):
                return next(option["currentValue"] for option in snapshot["options"] if option["id"] == "mode")

            try:
                client = start()
                self.assertIn("antigravity_session_modes", client.capabilities)
                thread = client.call("threads/start", {"agent": "antigravity", "workspace": str(workspace)})["thread"]["id"]
                target = {"thread_id": thread, "workspace": str(workspace)}
                selected = client.call("threads/options/set", dict(target, id="mode", value="plan"))
                self.assertEqual(current(selected), "plan")
                self.assertFalse(selected.get("mode_restore_required", False))
                deadline = time.monotonic() + 5
                while not any(event.get("event") == "thread/options/updated"
                              and event.get("params", {}).get("thread_id") == thread
                              and current(event["params"]) == "plan" for event in client.events):
                    client.events.append(client.receive(deadline))
                client.close()
                stop()

                (workspace / "reject-plan").touch()
                client = start()
                # Initial recovery may be surfaced as an error or an acknowledged
                # recovery-required snapshot; later GET must always be reachable.
                try:
                    client.call("threads/resume", target)
                except RuntimeError as error:
                    self.assertIn("request_rejected", str(error))
                snapshot = client.call("threads/options", target)
                self.assertTrue(snapshot["mode_restore_required"])
                self.assertEqual(current(snapshot), "default")
                attempts = len(calls("session/set_config_option"))
                cursor, instance = client.cursor, client.instance
                client.close()
                client = AttachedRPC(control[0], state, workspace, cursor, instance)
                client.sequence = 100
                self.assertTrue(client.call("threads/options", target)["mode_restore_required"])
                self.assertEqual(len(calls("session/set_config_option")), attempts)
                with self.assertRaisesRegex(RuntimeError, "request_rejected:turn/start"):
                    client.call("turn/start", dict(target, text="Must not reach the agent"))
                self.assertEqual(calls("session/prompt"), [])
                client.close()
                stop()

                client = start()
                self.assertTrue(client.call("threads/options", target)["mode_restore_required"])
                self.assertEqual(len(calls("session/set_config_option")), attempts)
                recovered = client.call("threads/options/set", dict(target, id="mode", value="default"))
                self.assertEqual(current(recovered), "default")
                self.assertFalse(recovered.get("mode_restore_required", False))
                self.assertEqual(len(calls("session/set_config_option")), attempts + 1)
                client.call("turn/start", dict(target, text="Recovered synthetic turn"))
                deadline = time.monotonic() + 5
                while not calls("session/prompt") and time.monotonic() < deadline:
                    time.sleep(.05)
                self.assertEqual(len(calls("session/prompt")), 1)
            finally:
                if client:
                    client.close()
                stop()


@unittest.skipUnless(HOST and AGY and os.name == "posix", "requires candidate and authenticated native AGY")
class NativeAntigravityModeTests(unittest.TestCase):
    def test_native_catalog_and_ack_without_inference(self):
        with temp_supervisor_dir(prefix="modex-native-agy-modes-") as directory:
            root = Path(directory)
            workspace, state = root / "workspace", root / "state"
            workspace.mkdir()
            codex = root / "codex"
            codex.write_text(f"#!{sys.executable}\n{FIXTURE}")
            codex.chmod(0o700)
            control = [str(Path(HOST).resolve()), "--state-dir", str(state)]
            client = None
            try:
                started = subprocess.run(control + ["--background", "--workspace", str(workspace),
                                                   "--codex", str(codex), "--agy", AGY],
                                         capture_output=True, timeout=30)
                self.assertEqual(started.returncode, 0, "isolated native mode host did not start")
                client = AttachedRPC(control[0], state, workspace)
                threads = [client.call("threads/start", {"agent": "antigravity", "workspace": str(workspace)})["thread"]["id"]
                           for _ in range(2)]
                targets = [{"thread_id": thread, "workspace": str(workspace)} for thread in threads]
                snapshots = [client.call("threads/options", target) for target in targets]
                modes = [next(option for option in snapshot["options"] if option["id"] == "mode") for snapshot in snapshots]
                initial = modes[0]["currentValue"]
                offered = {choice["value"] for choice in modes[0]["options"]}
                self.assertIn("plan", offered)
                self.assertTrue(all(choice.get("description") for choice in modes[0]["options"]))
                changed = client.call("threads/options/set", dict(targets[0], id="mode", value="plan"))
                self.assertEqual(next(option["currentValue"] for option in changed["options"] if option["id"] == "mode"), "plan")
                other = client.call("threads/options", targets[1])
                self.assertEqual(next(option["currentValue"] for option in other["options"] if option["id"] == "mode"), modes[1]["currentValue"])
                client.call("threads/options/set", dict(targets[0], id="mode", value=initial))
                self.assertFalse(any(event.get("event") == "turn/started" for event in client.events))
            finally:
                if client:
                    client.close()
                self.assertEqual(stop_supervisor(control, state, timeout=10).returncode, 0)
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())
