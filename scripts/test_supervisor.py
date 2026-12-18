"""Black-box lifecycle tests; set MODEX_HOST_BINARY to a built modex-host."""
import errno
import json
import os
from pathlib import Path
import queue
import shutil
import socket
import subprocess
import sys
import threading
import time
import unittest

if str(Path(__file__).resolve().parent) not in sys.path:
    sys.path.insert(0, str(Path(__file__).resolve().parent))

import live_supervisor_smoke
from live_supervisor_smoke import stop_supervisor, temp_supervisor_dir

BINARY = os.environ.get("MODEX_HOST_BINARY")


@unittest.skipUnless(BINARY and os.name == "posix", "requires built host and Unix private-state support")
class SupervisorLifecycleTests(unittest.TestCase):
    def test_failed_start_cleans_private_state(self):
        with temp_supervisor_dir(prefix="modex-failed-supervisor-") as directory:
            state = Path(directory) / "state"
            command = [str(Path(BINARY).resolve()), "--supervise", "--workspace", directory,
                       "--state-dir", str(state), "--codex", str(Path(directory) / "missing-codex")]
            failed = subprocess.run(command, capture_output=True, text=True, timeout=10)
            self.assertNotEqual(failed.returncode, 0)
            if (state / "owner.lock").exists():
                self.assertEqual((state / "owner.lock").read_text(), "modex-flock-v1\n")
            self.assertFalse((state / "endpoint.json").exists())

    def test_detach_replay_auth_exclusive_stop_and_cleanup(self):
        with temp_supervisor_dir(prefix="modex-supervisor-test-") as directory:
            root = Path(directory)
            state = root / "state"
            fake = root / "fake-codex"
            fake.write_text("#!" + sys.executable + "\n" + '''import json,sys,time,threading
__import__('pathlib').Path('fixture.pid').write_text(str(__import__('os').getpid()))
lock=threading.Lock()
def send(frame):
 with lock:
  print(json.dumps(frame),flush=True)
def delayed():
 time.sleep(.25)
 send({'method':'turn/completed','params':{'threadId':'one','turn':{'id':'turn','status':'completed'}}})
for line in sys.stdin:
 r=json.loads(line);m=r.get('method');i=r.get('id')
 if m=='initialized':continue
 if m=='initialize':result={}
 elif m=='config/read':result={'config':{'model':'fixture','model_provider':'fixture'}}
 elif m in ('thread/read','thread/resume'):
  result={'thread':{'id':'one','cwd':__import__('os').getcwd()}}
  if r.get('params',{}).get('includeTurns'):
   result['thread']['turns']=[{'id':'large','status':'completed','items':[{'id':'answer','type':'agentMessage','text':'x'*(3*1024*1024)}]}]
 elif m=='turn/start':
  result={'turn':{'id':'turn'}}
  threading.Thread(target=delayed,daemon=True).start()
 else:result={}
 send({'id':i,'result':result})
''')
            fake.chmod(0o700)
            base = [str(Path(BINARY).resolve()), "--state-dir", str(state)]
            launch = base + ["--background", "--workspace", str(root), "--codex", str(fake)]
            started = subprocess.run(launch, capture_output=True, text=True, timeout=40)
            self.assertEqual(started.returncode, 0, started.stderr)
            try:
                endpoint = json.loads((state / "endpoint.json").read_text())
                self.assertEqual((state / "endpoint.json").stat().st_mode & 0o777, 0o600)
                duplicate = subprocess.run(launch, capture_output=True, text=True, timeout=5)
                self.assertNotEqual(duplicate.returncode, 0)

                def connect(token=None, cursor=0, instance=None):
                    host, port = endpoint["address"].split(":")
                    sock = socket.create_connection((host, int(port)), timeout=3)
                    reader = sock.makefile("rb")
                    hello = {"token": token or endpoint["token"], "cursor": cursor,
                             "instance": instance or endpoint["instance"]}
                    sock.sendall(json.dumps(hello).encode() + b"\n")
                    return sock, reader, json.loads(reader.readline())

                bad, reader, ack = connect(token="invalid")
                self.assertIn("error", ack)
                reader.close()
                bad.close()
                first, reader, ack = connect()
                self.assertTrue(ack["ready"])
                # History projection duplicates text/display_text: this response exceeds 4 MiB.
                first.sendall(json.dumps({"id": 90, "method": "threads/read", "params": {
                    "thread_id": "one", "include_turns": True}}).encode() + b"\n")
                while True:
                    line = reader.readline()
                    self.assertTrue(line, "large history killed the supervisor")
                    history = json.loads(line)["message"]
                    if history.get("id") == 90:
                        self.assertEqual(len(history["result"]["messages"][0]["text"]), 3 * 1024 * 1024)
                        break
                first.sendall(b'{"id":91,"method":"status"}\n')
                while True:
                    status = json.loads(reader.readline())["message"]
                    if status.get("id") == 91:
                        self.assertIn("result", status)
                        break
                second, other_reader, rejected = connect()
                self.assertIn("error", rejected)
                other_reader.close()
                second.close()
                first.sendall(json.dumps({"id": 1, "method": "turn/start", "params": {
                    "thread_id": "one", "text": "fixture"}}).encode() + b"\n")
                cursor = 0
                while True:
                    entry = json.loads(reader.readline())
                    cursor = entry["seq"]
                    if entry["message"].get("id") == 1:
                        self.assertIn("result", entry["message"])
                        break
                reader.close()
                first.close()
                time.sleep(.5)
                again, replay_reader, ack = connect(cursor=cursor)
                self.assertTrue(ack["ready"])
                replay = json.loads(replay_reader.readline())
                self.assertGreater(replay["seq"], cursor)
                self.assertEqual(replay["message"]["event"], "turn/completed")
                replay_reader.close()
                again.close()

                # The CLI transport also attaches without printing its token.
                attached = subprocess.Popen(base + ["--attach", "--cursor", str(cursor),
                    "--instance", endpoint["instance"]], stdin=subprocess.PIPE,
                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                lines = queue.Queue()
                def read_lines():
                    for line in attached.stdout:
                        lines.put(json.loads(line))
                worker = threading.Thread(target=read_lines, daemon=True)
                worker.start()
                try:
                    self.assertTrue(lines.get(timeout=3)["ready"])
                    self.assertEqual(lines.get(timeout=3)["message"]["event"], "turn/completed")
                    attached.stdin.close()
                    self.assertEqual(attached.wait(timeout=5), 0)
                finally:
                    if attached.poll() is None:
                        attached.kill()
                        attached.wait()
                    worker.join(timeout=2)
                    attached.stdout.close()
                    attached.stderr.close()
            finally:
                stopped = stop_supervisor(base, state, timeout=5)
                self.assertEqual(stopped.returncode, 0, stopped.stderr)
                self.assertEqual((state / "owner.lock").read_text(), "modex-flock-v1\n")
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())
                pid = int((root / "fixture.pid").read_text())
                deadline = time.monotonic() + 3
                alive = True
                while alive and time.monotonic() < deadline:
                    try:
                        os.kill(pid, 0)
                        time.sleep(.02)
                    except ProcessLookupError:
                        alive = False
                self.assertFalse(alive, "supervisor left an orphan app-server")


class SupervisorTeardownHelperTests(unittest.TestCase):
    @unittest.skipUnless(os.name == "posix", "requires POSIX fcntl locks")
    def test_stop_supervisor_waits_for_engine_and_locks(self):
        with temp_supervisor_dir(prefix="modex-stop-helper-") as directory:
            root = Path(directory)
            state = root / "state"
            engine_dir = state / "engine"
            engine_dir.mkdir(parents=True)
            owner_lock = state / "owner.lock"
            engine_lock = engine_dir / "owner.lock"
            owner_lock.write_text("modex-flock-v1\n")
            engine_lock.write_text("modex-flock-v1\n")

            stop_flag = root / "do-stop"
            ready_flag = root / "ready"
            holder_script = root / "holder.py"
            holder_script.write_text(
                "import fcntl, json, os, time\n"
                "from pathlib import Path\n"
                f"state = Path({str(state)!r})\n"
                "ep = state / 'endpoint.json'\n"
                "eng = state / 'engine' / 'engine.json'\n"
                "f1 = open(state / 'owner.lock', 'rb')\n"
                "f2 = open(state / 'engine' / 'owner.lock', 'rb')\n"
                "fcntl.flock(f1.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)\n"
                "fcntl.flock(f2.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)\n"
                "ep.write_text(json.dumps({'pid': os.getpid()}))\n"
                "eng.write_text(json.dumps({'pid': os.getpid()}))\n"
                f"Path({str(ready_flag)!r}).write_text('ready')\n"
                f"flag = Path({str(stop_flag)!r})\n"
                "deadline = time.monotonic() + 5\n"
                "while not flag.exists() and time.monotonic() < deadline:\n"
                "    time.sleep(0.01)\n"
                "ep.unlink(missing_ok=True)\n"
                "eng.unlink(missing_ok=True)\n"
                "time.sleep(0.15)\n"
                "fcntl.flock(f2.fileno(), fcntl.LOCK_UN)\n"
                "fcntl.flock(f1.fileno(), fcntl.LOCK_UN)\n"
                "f2.close()\n"
                "f1.close()\n"
            )
            control_script = root / "control.py"
            control_script.write_text(
                "import sys\n"
                "from pathlib import Path\n"
                "assert '--stop' in sys.argv\n"
                f"Path({str(stop_flag)!r}).write_text('stop')\n"
            )

            proc = subprocess.Popen([sys.executable, str(holder_script)])
            try:
                deadline = time.monotonic() + 5
                while not ready_flag.exists() and time.monotonic() < deadline:
                    self.assertIsNone(proc.poll(), "lock holder exited prematurely")
                    time.sleep(0.01)
                self.assertTrue(ready_flag.exists(), "lock holder did not become ready")

                started = time.monotonic()
                res = stop_supervisor([sys.executable, str(control_script)], state, timeout=5.0)
                elapsed = time.monotonic() - started

                self.assertEqual(res.returncode, 0)
                self.assertGreaterEqual(elapsed, 0.12)
                self.assertLess(elapsed, 2.0, "stop_supervisor stalled on exited zombie child")
                self.assertFalse((state / "endpoint.json").exists())
                self.assertFalse((state / "engine" / "engine.json").exists())
                self.assertEqual(owner_lock.read_text(), "modex-flock-v1\n")
                self.assertEqual(proc.wait(timeout=1), 0)
            finally:
                if proc.poll() is None:
                    proc.kill()
                proc.wait(timeout=5)

    def test_stop_supervisor_raises_on_stuck_files_and_handles_pid_edge_cases(self):
        with temp_supervisor_dir(prefix="modex-stop-timeout-") as directory:
            root = Path(directory)
            state = root / "state"
            state.mkdir()
            (state / "endpoint.json").write_text('{"pid": 1}')
            noop_control = root / "noop.py"
            noop_control.write_text("import sys; assert '--stop' in sys.argv\n")

            with self.assertRaises(TimeoutError):
                stop_supervisor([sys.executable, str(noop_control)], state, timeout=0.1)

            if os.name == "posix":
                self.assertFalse(live_supervisor_smoke._pid_alive(os.getpid(), expected_start="mismatch-start"))
                proc = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(5)"])
                try:
                    info = live_supervisor_smoke._proc_stat_info(proc.pid)
                    self.assertIsNotNone(info)
                    self.assertTrue(live_supervisor_smoke._pid_alive(proc.pid, expected_start=info[1]))
                    self.assertFalse(live_supervisor_smoke._pid_alive(proc.pid, expected_start="0"))
                finally:
                    proc.terminate()
                    proc.wait(timeout=5)

    @unittest.skipUnless(os.name == "posix" and shutil.which("ps"), "requires POSIX ps")
    def test_ps_stat_fallback_handles_live_zombie_and_start_mismatch(self):
        orig_has_proc = live_supervisor_smoke._has_proc
        live_supervisor_smoke._has_proc = lambda: False
        try:
            proc = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(5)"])
            try:
                info = live_supervisor_smoke._proc_stat_info(proc.pid)
                self.assertIsNotNone(info)
                self.assertTrue(info[1])
                self.assertTrue(live_supervisor_smoke._pid_alive(proc.pid, expected_start=info[1]))
                self.assertFalse(live_supervisor_smoke._pid_alive(proc.pid, expected_start="0"))
            finally:
                proc.terminate()
                proc.wait(timeout=5)

            zproc = subprocess.Popen([sys.executable, "-c", "pass"])
            try:
                deadline = time.monotonic() + 2
                while time.monotonic() < deadline:
                    zinfo = live_supervisor_smoke._ps_stat_info(zproc.pid)
                    if zinfo is None or zinfo[0].startswith("Z"):
                        break
                    time.sleep(0.01)
                self.assertFalse(live_supervisor_smoke._pid_alive(zproc.pid))
            finally:
                zproc.wait(timeout=5)
        finally:
            live_supervisor_smoke._has_proc = orig_has_proc

    def test_temp_supervisor_dir_retries_transient_enotempty(self):
        real_rmtree = shutil.rmtree
        captured_path = None
        attempts = 0

        def flaky_rmtree(path, *args, **kwargs):
            nonlocal attempts
            attempts += 1
            if attempts <= 2:
                raise OSError(errno.ENOTEMPTY, "Directory not empty", "checkpoints")
            return real_rmtree(path, *args, **kwargs)

        orig_rmtree = live_supervisor_smoke.shutil.rmtree
        live_supervisor_smoke.shutil.rmtree = flaky_rmtree
        try:
            with temp_supervisor_dir(prefix="modex-retry-ok-", cleanup_timeout=1.0) as directory:
                captured_path = Path(directory)
                marker = captured_path / "checkpoints"
                marker.mkdir()
                (marker / "tmp").write_text("x")
            self.assertEqual(attempts, 3)
            self.assertFalse(captured_path.exists())

            always_fails = 0

            def stuck_rmtree(path, *args, **kwargs):
                nonlocal always_fails
                always_fails += 1
                raise OSError(errno.ENOTEMPTY, "Directory not empty", "checkpoints")

            live_supervisor_smoke.shutil.rmtree = stuck_rmtree
            stuck_path = None
            with self.assertRaises(OSError) as ctx:
                with temp_supervisor_dir(prefix="modex-retry-fail-", cleanup_timeout=0.1) as directory:
                    stuck_path = Path(directory)
            self.assertEqual(ctx.exception.errno, errno.ENOTEMPTY)
            self.assertGreaterEqual(always_fails, 1)
            if stuck_path is not None and stuck_path.exists():
                real_rmtree(stuck_path)

            non_transient = 0

            def fatal_rmtree(path, *args, **kwargs):
                nonlocal non_transient
                non_transient += 1
                raise OSError(errno.EINVAL, "Invalid argument", "checkpoints")

            live_supervisor_smoke.shutil.rmtree = fatal_rmtree
            fatal_path = None
            with self.assertRaises(OSError) as fatal_ctx:
                with temp_supervisor_dir(prefix="modex-retry-fatal-", cleanup_timeout=1.0) as directory:
                    fatal_path = Path(directory)
            self.assertEqual(fatal_ctx.exception.errno, errno.EINVAL)
            self.assertEqual(non_transient, 1)
            if fatal_path is not None and fatal_path.exists():
                real_rmtree(fatal_path)
        finally:
            live_supervisor_smoke.shutil.rmtree = orig_rmtree


if __name__ == "__main__":
    unittest.main()
