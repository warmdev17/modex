"""Opt-in paid reconnect check; never replays a submitted turn."""
import argparse
import contextlib
import errno
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

try:
    import fcntl
except ImportError:
    fcntl = None

if str(Path(__file__).resolve().parent) not in sys.path:
    sys.path.insert(0, str(Path(__file__).resolve().parent))

from live_provider_smoke import RPC, wait_turn


def _has_proc():
    return Path("/proc").is_dir()


def _ps_stat_info(pid):
    try:
        res = subprocess.run(
            ["ps", "-o", "stat=", "-o", "lstart=", "-p", str(pid)],
            env=dict(os.environ, LC_ALL="C"),
            capture_output=True,
            text=True,
            timeout=2,
        )
    except (FileNotFoundError, subprocess.SubprocessError):
        return "?", None
    if res.returncode != 0:
        return None
    line = res.stdout.strip()
    if not line:
        return None
    parts = line.split(None, 1)
    state = parts[0]
    start = parts[1].strip() if len(parts) > 1 and parts[1].strip() else None
    return state, start


def _proc_stat_info(pid):
    if _has_proc():
        try:
            stat = Path(f"/proc/{pid}/stat").read_text()
        except (FileNotFoundError, ProcessLookupError):
            return None
        except OSError:
            return "?", None
        rparen = stat.rfind(")")
        if rparen != -1:
            fields = stat[rparen + 1 :].split()
            if fields:
                return fields[0], (fields[19] if len(fields) > 19 else None)
        return "?", None
    return _ps_stat_info(pid)


def _read_pid_identity(path):
    try:
        pid = json.loads(Path(path).read_text()).get("pid")
    except (OSError, ValueError, TypeError, AttributeError):
        return None
    if type(pid) is not int or pid <= 0 or pid == os.getpid():
        return None
    if os.name != "posix":
        return pid, None
    info = _proc_stat_info(pid)
    if info is None or info[0].startswith("Z"):
        return None
    return pid, info[1]


def _pid_alive(pid, expected_start=None):
    try:
        os.kill(pid, 0)
    except (ProcessLookupError, PermissionError):
        return False
    info = _proc_stat_info(pid)
    if info is None:
        return False
    state, start = info
    if state.startswith("Z"):
        return False
    if expected_start is not None and start is not None and start != expected_start:
        return False
    return True


def _lock_held(path):
    try:
        with open(path, "rb") as handle:
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            fcntl.flock(handle.fileno(), fcntl.LOCK_UN)
            return False
    except FileNotFoundError:
        return False
    except OSError as err:
        if err.errno in (errno.EACCES, errno.EAGAIN, errno.EWOULDBLOCK):
            return True
        raise


def stop_supervisor(control, state, timeout=10.0):
    state_dir = Path(state)
    endpoint_path = state_dir / "endpoint.json"
    engine_endpoint_path = state_dir / "engine" / "engine.json"
    lock_paths = (state_dir / "owner.lock", state_dir / "engine" / "owner.lock")
    targets = [ident for ident in (_read_pid_identity(endpoint_path), _read_pid_identity(engine_endpoint_path)) if ident is not None]

    stopped = subprocess.run(list(control) + ["--stop"], capture_output=True, text=True, timeout=timeout)

    deadline = time.monotonic() + timeout
    files_gone = False
    locks_free = True
    while True:
        files_gone = (not endpoint_path.exists()) and (not engine_endpoint_path.exists())
        procs_dead = True if os.name != "posix" else not any(_pid_alive(pid, start) for pid, start in targets)
        locks_free = True if (os.name != "posix" or fcntl is None) else not any(_lock_held(path) for path in lock_paths)
        if files_gone and procs_dead and locks_free:
            break
        if time.monotonic() >= deadline:
            break
        time.sleep(0.05)

    if stopped.returncode == 0 and (not files_gone or not locks_free):
        raise TimeoutError(
            f"supervisor teardown did not complete within {timeout}s in {state_dir} "
            f"(files_gone={files_gone}, locks_free={locks_free})"
        )
    return stopped


@contextlib.contextmanager
def temp_supervisor_dir(prefix="modex-", cleanup_timeout=3.0):
    directory = tempfile.mkdtemp(prefix=prefix)
    try:
        yield directory
    finally:
        deadline = time.monotonic() + cleanup_timeout
        transient = tuple(
            code for code in (
                getattr(errno, "ENOTEMPTY", None),
                getattr(errno, "EBUSY", None),
                getattr(errno, "EEXIST", None),
                getattr(errno, "EACCES", None),
                getattr(errno, "EPERM", None),
            )
            if code is not None
        )
        while True:
            try:
                shutil.rmtree(directory)
                break
            except FileNotFoundError:
                break
            except OSError as err:
                if err.errno not in transient or time.monotonic() >= deadline:
                    raise
                time.sleep(0.05)


class AttachedRPC(RPC):
    def __init__(self, host, state, workspace, cursor=0, instance=None):
        argv = [host, "--attach", "--state-dir", str(state), "--cursor", str(cursor)]
        if instance:
            argv += ["--instance", instance]
        super().__init__(argv, workspace)
        hello = RPC.receive(self, time.monotonic() + 10)
        if not hello.get("ready"):
            self.close()
            raise RuntimeError("attach_failed")
        self.instance = hello["instance"]
        self.capabilities = hello.get("capabilities", [])
        self.cursor = cursor
        if hello.get("resynced"):
            checkpoint = hello.get("cursor")
            if cursor != 0 or type(checkpoint) is not int or checkpoint <= 0:
                self.close()
                raise RuntimeError("invalid_journal_checkpoint")
            self.cursor = checkpoint

    def receive(self, deadline):
        entry = RPC.receive(self, deadline)
        if "seq" not in entry or "message" not in entry:
            raise RuntimeError("invalid_journal_entry")
        if entry["seq"] != self.cursor + 1:
            raise RuntimeError("journal_sequence_gap")
        self.cursor = entry["seq"]
        return entry["message"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", required=True)
    parser.add_argument("--codex", default="codex")
    parser.add_argument("--model", required=True)
    parser.add_argument("--report", type=Path)
    args = parser.parse_args()
    report = {"passed": False}
    host = str(Path(args.host).resolve())
    client = None
    with temp_supervisor_dir(prefix="modex-live-supervisor-") as directory:
        root = Path(directory)
        workspace = root / "workspace"
        workspace.mkdir()
        state = root / "state"
        control = [host, "--state-dir", str(state)]
        launched = False
        try:
            start = subprocess.run(control + ["--background", "--workspace", str(workspace),
                "--codex", args.codex], capture_output=True, timeout=40)
            if start.returncode:
                raise RuntimeError("background_start_failed")
            launched = True
            client = AttachedRPC(host, state, workspace)
            status = client.call("status")
            report["provider"] = status["config"].get("provider")
            created = client.call("threads/start", {"model": args.model})
            report["test_model"] = created["model"]
            client.call("turn/start", {"thread_id": created["thread"]["id"], "text":
                "Reply exactly MODEX_RECONNECTED_OK. Do not call tools."})
            cursor, instance = client.cursor, client.instance
            client.close()
            client = None
            report["detached_after_turn_ack"] = True
            time.sleep(3)
            client = AttachedRPC(host, state, workspace, cursor, instance)
            # Match request IDs across this journal; never resend turn/start.
            client.sequence = 100
            report["same_supervisor_instance"] = client.instance == instance
            report["turn_after_reconnect"] = wait_turn(client, "MODEX_RECONNECTED_OK", workspace)
            report["cursor_advanced"] = client.cursor > cursor
            report["passed"] = (report["turn_after_reconnect"]["passed"] and
                                report["same_supervisor_instance"] and report["cursor_advanced"])
        except Exception as error:
            report["failure"] = str(error) if type(error) is RuntimeError else type(error).__name__
        finally:
            if client:
                client.close()
            if launched:
                stopped = stop_supervisor(control, state, timeout=10)
                report["stop_acknowledged"] = stopped.returncode == 0
                report["state_cleaned"] = (
                    (state / "owner.lock").read_text() == "modex-flock-v1\n"
                    and not (state / "endpoint.json").exists()
                    and not (state / "engine" / "engine.json").exists()
                )
                report["passed"] = report["passed"] and report["stop_acknowledged"] and report["state_cleaned"]
    print(json.dumps(report, indent=2))
    if args.report:
        args.report.write_text(json.dumps(report, indent=2) + "\n")
    return 0 if report["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
