#!/usr/bin/env python3
"""The project's stack in a cloud session, from [cloud] in kitt.toml:

  python3 stack.py start     install (when the environment does not have it), start, ready
  python3 stack.py stop      the stop lines, all of them, whatever fails

Run it in the repo. The last line of start is the result:

  STACK READY ...       every line ran, the stack answers (exit 0)
  STACK NONE ...        the project has nothing to start (exit 0)
  STACK NOT READY: ...  what failed and how; the end of its output stands above (exit 1)

Everything the lines print is in the folder KITT_STACK, /tmp/kitt-stack.
"""
import os
import re
import shutil
import signal
import subprocess
import sys
import time
from pathlib import Path

try:
    import tomllib
except ImportError:
    sys.exit("STACK NOT READY: this session's python3 is older than 3.11 and cannot read kitt.toml")

LOGS = Path(os.environ.get("KITT_STACK", "/tmp/kitt-stack"))
# What the environment's setup script installed, one line each (factory-setup/setup-script.sh).
INSTALLED = Path(os.environ.get("KITT_INSTALLED", "/opt/kitt/installed"))
INSTALL_WAIT = 20 * 60
RETRY = 3


class Failed(Exception):
    pass


def seconds(text, default=600):
    if not text:
        return default
    m = re.fullmatch(r"(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?", text)
    total = sum(int(n or 0) * unit for n, unit in zip(m.groups(), (3600, 60, 1))) if m else 0
    if not total:
        raise Failed(f"[cloud] {text!r} is no time such as 20m")
    return total


def filled(line, cfg, root):
    """kitt's placeholders, with their meaning in the cloud: one checkout, on its base ports."""
    ports = {a.get("name"): a.get("port") for a in cfg.get("app", [])}
    branch = subprocess.run(["git", "branch", "--show-current"], cwd=root, capture_output=True, text=True).stdout.strip()
    fixed = {"root": root.as_posix(), "main": root.as_posix(), "slot": "0", "lane": branch, "base": "origin/" + cfg.get("base", "main")}

    def value(m):
        if m[1] == "port":
            return str(ports.get(m[2]) or m[0])
        return m[0] if m[2] else fixed[m[1]]

    return re.sub(r"\{(port|root|main|slot|lane|base)(?::([\w-]+))?\}", value, line)


def end(proc):
    """Stops a line that ran out of time, with what it started."""
    if os.name == "posix":
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    else:
        proc.kill()
    proc.wait()


def run(line, log, root, wait):
    """Runs one line. Its output goes to a file and not a pipe: a server the line leaves
    behind keeps the output open, and a pipe would then never end."""
    with open(log, "ab") as out:
        proc = subprocess.Popen(["sh", "-c", line], cwd=root, stdin=subprocess.DEVNULL, stdout=out,
                                stderr=subprocess.STDOUT, start_new_session=True)
        try:
            return proc.wait(timeout=max(wait, 1))
        except subprocess.TimeoutExpired:
            end(proc)
            return None


def tail(log, lines=25):
    text = log.read_text("utf-8", "replace").strip().splitlines()[-lines:]
    print(f"--- the end of {log.as_posix()}")
    print("\n".join(text) or "(it printed nothing)")
    print("---")


def one(kind, i, lines, cfg, root, deadline, retry=False):
    """One line of a list, or Failed. ready is tried again until the time is up: a plain
    curl may stand there, as well as a command that waits by itself."""
    line, log, began = lines[i], LOGS / f"{kind}-{i + 1}.log", time.monotonic()
    name = f"{kind} {i + 1}/{len(lines)}"
    log.write_bytes(b"")
    code = 0
    while True:
        left = deadline - time.monotonic()
        last, code = code, run(filled(line, cfg, root), log, root, left) if left > 0 else None
        took = round(time.monotonic() - began)
        if code == 0:
            print(f"{name}: ok, {took}s: {line}", flush=True)
            return
        if not retry or code is None or deadline - time.monotonic() <= RETRY:
            break
        time.sleep(RETRY)
    tail(log)
    how = f"exited {code}" if code is not None else f"was not done in time (last exit {last})" if last else "was not done in time"
    raise Failed(f"{name} {how} after {took}s: {line}")


def docker():
    """A cloud session has Docker, but nothing says that its daemon runs."""
    if os.environ.get("CLAUDE_CODE_REMOTE") != "true" or not shutil.which("dockerd"):
        return
    up = lambda: subprocess.run(["docker", "info"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0
    if up():
        return
    with open(LOGS / "dockerd.log", "ab") as out:
        subprocess.Popen(["dockerd"], stdin=subprocess.DEVNULL, stdout=out, stderr=subprocess.STDOUT, start_new_session=True)
    for _ in range(30):
        time.sleep(1)
        if up():
            print("docker: the daemon was not running, started it")
            return
    print(f"docker: the daemon does not start, see {LOGS / 'dockerd.log'}")


def start(cfg, cloud, root):
    began = time.monotonic()
    wait = seconds(cloud.get("stack_wait"))
    install, lines, ready = (cloud.get(k, []) for k in ("install", "start", "ready"))
    if lines and not ready:
        raise Failed("[cloud] has start and no ready: nothing says when the stack answers")
    if install or lines:
        docker()
    if install:
        have = INSTALLED.read_text("utf-8").splitlines() if INSTALLED.exists() else None
        if have == install:
            print("install: the environment has it")
        else:
            why = "its setup script has other lines" if have is not None else "it has none of it, or its setup script failed"
            print(f"install: not from the environment ({why}), running it now", flush=True)
            deadline = time.monotonic() + INSTALL_WAIT
            for i in range(len(install)):
                one("install", i, install, cfg, root, deadline)
    if not lines:
        return "STACK NONE: [cloud] has no start"
    deadline = time.monotonic() + wait
    for i in range(len(lines)):
        one("start", i, lines, cfg, root, deadline)
    for i in range(len(ready)):
        one("ready", i, ready, cfg, root, deadline, retry=True)
    return f"STACK READY after {round(time.monotonic() - began)}s"


def stop(cfg, cloud, root):
    lines, bad = cloud.get("stop", []), 0
    for i in range(len(lines)):
        try:
            one("stop", i, lines, cfg, root, time.monotonic() + 120)
        except Failed as e:
            bad += 1
            print(e)
    return f"STACK STOPPED, {bad} of {len(lines)} lines failed" if bad else "STACK STOPPED"


def main():
    if len(sys.argv) != 2 or sys.argv[1] not in ("start", "stop"):
        print("usage: stack.py start|stop", file=sys.stderr)
        return 2
    try:
        top = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True)
        root = Path(top.stdout.strip() or ".").resolve()
        try:
            cfg = tomllib.loads((root / "kitt.toml").read_text("utf-8"))
        except (OSError, tomllib.TOMLDecodeError) as e:
            raise Failed(f"kitt.toml cannot be read: {e}")
        cloud = cfg.get("cloud")
        if not cloud:
            print("STACK NONE: kitt.toml has no [cloud]")
            return 0
        LOGS.mkdir(parents=True, exist_ok=True)
        print((start if sys.argv[1] == "start" else stop)(cfg, cloud, root))
        return 0
    except Failed as e:
        print(f"STACK NOT READY: {e}")
        return 1


sys.exit(main())
