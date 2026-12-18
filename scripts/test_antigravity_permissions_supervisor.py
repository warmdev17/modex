"""Opt-in safe permission metadata, native option identity and replay lifecycle."""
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
COMMAND = "printf 'SYNTHETIC_PERMISSION'\nprintf done"
ASK = '''                if text.startswith("PERMISSION_"):
                    agy_permission = agy_prompt = request["id"]
                    tool = {"name":"run_command", "kind":"execute", "title":"Run fixture command",
                            "rawInput":{"CommandLine":COMMAND,"secret":"PRIVATE"},
                            "args":{"CommandLine":COMMAND},"rawOutput":"PRIVATE"}
                    if text == "PERMISSION_INCOMPLETE": tool["rawInput"].pop("CommandLine")
                    print(json.dumps({"jsonrpc":"2.0","id":"permission-fixture","method":"session/request_permission",
                        "params":{"sessionId":"agy-native","toolCall":tool,"options":[
                            {"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"},
                            {"optionId":"forever","kind":"allow_always"}]}}),flush=True)
                    continue
'''


@unittest.skipUnless(HOST and os.name == "posix", "requires a built Unix host")
class AntigravityPermissionsSupervisorTests(unittest.TestCase):
    def test_context_replays_native_once_response_and_stop(self):
        with temp_supervisor_dir(prefix="modex-agy-permissions-") as directory:
            root = Path(directory)
            workspace, state = root / "workspace", root / "state"
            workspace.mkdir()
            source = "COMMAND=" + repr(COMMAND) + "\n" + FIXTURE
            source = source.replace('                if text == "sync-prompt-with-approval":', ASK + '                if text == "sync-prompt-with-approval":')
            source = source.replace('        if kind == "agy" and request.get("id") == "permission-fixture" and method is None:',
                '        if kind == "agy" and request.get("id") == "permission-fixture" and method is None:\n'
                '            with (Path(workspace)/"native-permission-replies.jsonl").open("a") as log: log.write(json.dumps(request)+"\\n")')
            compile(source, "native-permission-fixture", "exec")
            for name in ("codex", "agy"):
                binary = root / name
                binary.write_text(f"#!{sys.executable}\n{source}")
                binary.chmod(0o700)
            host = str(Path(HOST).resolve())
            control = [host, "--state-dir", str(state)]
            client = None

            def wait_event(method):
                deadline = time.monotonic() + 8
                while True:
                    frame = client.events.popleft() if client.events else client.receive(deadline)
                    if frame.get("event") == method:
                        return frame["params"]

            def replies():
                path = workspace / "native-permission-replies.jsonl"
                return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

            try:
                started = subprocess.run(control + ["--background", "--workspace", str(workspace), "--codex", str(root/"codex"), "--agy", str(root/"agy")], capture_output=True, timeout=30)
                self.assertEqual(started.returncode, 0)
                client = AttachedRPC(host, state, workspace)
                thread = client.call("threads/start", {"agent":"antigravity","workspace":str(workspace)})["thread"]["id"]
                target = {"thread_id":thread,"workspace":str(workspace)}
                for prompt, answer, option in (("PERMISSION_FULL","accept","allow"),("PERMISSION_INCOMPLETE","decline","deny")):
                    client.call("turn/start", dict(target,text=prompt))
                    decision = wait_event("decision/required")
                    context = decision["context"]
                    self.assertEqual(decision["thread_id"],thread)
                    if answer == "accept":
                        self.assertEqual(context,{"command":COMMAND,"cwd":str(workspace),"kind":"execute","reason":"Run fixture command","availableDecisions":["accept","decline"]})
                    else:
                        self.assertEqual(context["availableDecisions"],["decline"])
                        self.assertNotIn("command",context)
                        self.assertIn("native terminal",context["reason"])
                        with self.assertRaises(RuntimeError):
                            client.call("decision/respond",{"decision_id":decision["decision_id"],"result":{"decision":"accept"}})
                    self.assertNotIn("PRIVATE",json.dumps(decision))
                    cursor,instance = client.cursor,client.instance
                    client.close(); client = AttachedRPC(host,state,workspace,cursor,instance)
                    replay = wait_event("decision/required")
                    self.assertEqual(replay,decision)
                    before=len(replies())
                    params={"decision_id":decision["decision_id"],"result":{"decision":answer}}
                    client.call("decision/respond",params)
                    self.assertEqual(wait_event("decision/resolved")["decision_id"],decision["decision_id"])
                    wait_event("turn/completed")
                    self.assertEqual(len(replies()),before+1)
                    self.assertEqual(replies()[-1]["result"],{"outcome":{"outcome":"selected","optionId":option}})
                    with self.assertRaises(RuntimeError):client.call("decision/respond",params)
                started=client.call("turn/start",dict(target,text="PERMISSION_STOP"))
                decision=wait_event("decision/required")
                client.call("turn/interrupt",dict(target,turn_id=started["turn"]["id"]))
                self.assertEqual(wait_event("decision/resolved")["decision_id"],decision["decision_id"])
                wait_event("turn/completed")
                with self.assertRaises(RuntimeError):client.call("decision/respond",{"decision_id":decision["decision_id"],"result":{"decision":"accept"}})
            finally:
                if client:client.close()
                self.assertEqual(stop_supervisor(control, state, timeout=10).returncode, 0)
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())


if __name__ == "__main__":
    unittest.main()
