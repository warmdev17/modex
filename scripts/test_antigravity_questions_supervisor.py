"""Opt-in native AGY question identity and lifecycle through an isolated host."""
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

ASK = '''                if text.startswith("QUESTION_"):
                    agy_permission = agy_prompt = request["id"]
                    properties = {
                        "q1": {"type": "string", "title": "Which fixture color?", "oneOf": [
                            {"const": "1", "title": "Amber"}, {"const": "2", "title": "Celadon"}]},
                        "q1_other": {"type": "string", "title": "Other",
                                     "description": "Optional free-form answer to: Which fixture color?"}}
                    if text == "QUESTION_MULTI":
                        properties["q2"] = {"type": "string", "title": "Which fixture tree?", "oneOf": [
                            {"const": "1", "title": "Larch"}, {"const": "2", "title": "Pine"}]}
                        properties["q2_other"] = {"type": "string", "title": "Other",
                            "description": "Optional free-form answer to: Which fixture tree?"}
                    print(json.dumps({"jsonrpc": "2.0", "id": "question-fixture-" + text,
                        "method": "elicitation/create", "params": {"sessionId": "agy-native",
                        "toolCallId": "ask-fixture", "mode": "form", "message": "The agent has a question.",
                        "requestedSchema": {"type": "object", "properties": properties}}}), flush=True)
                    continue
'''
REPLY = '''        if kind == "agy" and method is None and str(request.get("id", "")).startswith("question-fixture-"):
            with (Path(workspace) / "native-answers.jsonl").open("a") as log:
                log.write(json.dumps(request) + "\\n")
            text_update("agent", "FORM_DONE" if "result" in request else "FORM_UNSUPPORTED")
            print(json.dumps({"jsonrpc": "2.0", "id": agy_permission,
                              "result": {"stopReason": "end_turn"}}), flush=True)
            agy_permission = agy_prompt = None
            continue
'''


@unittest.skipUnless(HOST and os.name == "posix", "requires a built Unix host")
class AntigravityQuestionsSupervisorTests(unittest.TestCase):
    def test_native_values_writein_cancel_reattach_and_stop(self):
        with temp_supervisor_dir(prefix="modex-agy-questions-") as directory:
            root = Path(directory)
            workspace, state = root / "workspace", root / "state"
            workspace.mkdir()
            source = FIXTURE.replace('                if text == "sync-prompt-with-approval":',
                                     ASK + '                if text == "sync-prompt-with-approval":')
            source = source.replace('        if kind == "agy" and request.get("id") == "permission-fixture" and method is None:',
                                    REPLY + '        if kind == "agy" and request.get("id") == "permission-fixture" and method is None:')
            compile(source, "native-question-fixture", "exec")
            for name in ("codex", "agy"):
                binary = root / name
                binary.write_text(f"#!{sys.executable}\n{source}")
                binary.chmod(0o700)
            host = str(Path(HOST).resolve())
            control = [host, "--state-dir", str(state)]
            client = None
            launched = False

            def wait_event(method, predicate=lambda _: True):
                deadline = time.monotonic() + 5
                while True:
                    frame = client.events.popleft() if client.events else client.receive(deadline)
                    if frame.get("event") == method and predicate(frame.get("params", {})):
                        return frame["params"]

            def native_replies():
                path = workspace / "native-answers.jsonl"
                return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

            try:
                started = subprocess.run(control + ["--background", "--workspace", str(workspace),
                    "--codex", str(root / "codex"), "--agy", str(root / "agy")], capture_output=True, timeout=30)
                self.assertEqual(started.returncode, 0)
                launched = True
                client = AttachedRPC(host, state, workspace)
                thread = client.call("threads/start", {"agent": "antigravity", "workspace": str(workspace)})["thread"]["id"]
                target = {"thread_id": thread, "workspace": str(workspace)}
                for prompt, answer, native in (
                    ("QUESTION_SELECT", {"answers": {"q1": {"answers": ["2"]}}}, {"action": "accept", "content": {"q1": "2"}}),
                    ("QUESTION_MULTI", {"answers": {"q1_other": {"answers": ["Amber"]}, "q2": {"answers": ["1"]}}},
                     {"action": "accept", "content": {"q1_other": "Amber", "q2": "1"}}),
                    ("QUESTION_CANCEL", {"decision": "cancel"}, {"action": "cancel"}),
                ):
                    before = len(native_replies())
                    client.call("turn/start", dict(target, text=prompt))
                    decision = wait_event("decision/required", lambda p: p.get("thread_id") == thread)
                    self.assertEqual(decision["method"], "item/tool/requestUserInput")
                    self.assertEqual(decision["context"]["questions"][0]["otherId"], "q1_other")
                    self.assertEqual(decision["context"]["questions"][0]["options"][1]["value"], "2")
                    self.assertEqual(len(decision["context"]["questions"]), 2 if prompt == "QUESTION_MULTI" else 1)
                    if prompt == "QUESTION_SELECT":
                        with self.assertRaisesRegex(RuntimeError, "request_rejected"):
                            client.call("decision/respond", {"decision_id": decision["decision_id"], "result": {"answers": {"q1": {"answers": ["Celadon"]}}}})
                        self.assertEqual(len(native_replies()), before)
                        client.close()
                        client = AttachedRPC(host, state, workspace)
                        client.sequence = 100
                        replay = wait_event("decision/required", lambda p: p.get("decision_id") == decision["decision_id"])
                        self.assertEqual(replay, decision)
                    client.call("decision/respond", {"decision_id": decision["decision_id"], "result": answer})
                    wait_event("decision/resolved", lambda p: p.get("decision_id") == decision["decision_id"])
                    wait_event("turn/completed", lambda p: p.get("threadId") == thread)
                    self.assertEqual(len(native_replies()), before + 1)
                    self.assertEqual(native_replies()[-1]["result"], native)
                    with self.assertRaisesRegex(RuntimeError, "request_rejected"):
                        client.call("decision/respond", {"decision_id": decision["decision_id"], "result": answer})
                    self.assertEqual(len(native_replies()), before + 1)
                client.call("turn/start", dict(target, text="QUESTION_STOP"))
                pending = wait_event("decision/required", lambda p: p.get("thread_id") == thread)
                client.call("turn/interrupt", dict(target, turn_id=pending["turn_id"]))
                wait_event("decision/resolved", lambda p: p.get("decision_id") == pending["decision_id"])
                wait_event("turn/completed", lambda p: p.get("threadId") == thread)
                with self.assertRaisesRegex(RuntimeError, "request_rejected"):
                    client.call("decision/respond", {"decision_id": pending["decision_id"], "result": {"decision": "cancel"}})
            finally:
                if client:
                    client.close()
                if launched:
                    self.assertEqual(stop_supervisor(control, state, timeout=10).returncode, 0)
                    self.assertFalse((state / "endpoint.json").exists())
                    self.assertFalse((state / "engine" / "engine.json").exists())
