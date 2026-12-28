"""Test doubles for external programs. No real agent accounts or prompts."""
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import time


def install(root, env, workyd):
    folder = root / "agent-fixtures"
    folder.mkdir()
    env.update(WORKY_FIXTURES=str(folder), WORKY_TEST_DAEMON=str(workyd),
               PATH=str(folder) + os.pathsep + env["PATH"],
               TEMP=str(folder), TMP=str(folder), TMPDIR=str(folder))
    for name in ("claude", "codex", "gemini"):
        if os.name == "nt":
            path = folder / (name + ".cmd")
            path.write_text(f'@echo off\n"{sys.executable}" -u "{__file__}" {name} %*\n',
                            encoding="utf-8")
        else:
            path = folder / name
            path.write_text(f'#!/bin/sh\nexec {shlex.quote(sys.executable)} -u '
                            f'{shlex.quote(__file__)} {name} "$@"\n', encoding="utf-8")
            path.chmod(0o700)


def main():
    folder = Path(os.environ["WORKY_FIXTURES"])
    cli = sys.argv[1]
    if cli == "codex":
        assert sys.argv[2:] == ["app-server"]
        assert json.loads(input())["method"] == "initialize"
        print('{"id":1,"result":{}}')
        assert json.loads(input())["method"] == "initialized"
        assert json.loads(input())["method"] == "account/rateLimits/read"
        print(json.dumps({"id": 2, "result": {"private": "unused-fixture",
              "rateLimits": {"primary": {"usedPercent": 37, "windowDurationMins": 300}}}}))
    elif cli == "claude":
        at = sys.argv.index("--settings")
        settings = json.loads(Path(sys.argv[at + 1]).read_text(encoding="utf-8"))
        command = shlex.split(settings["statusLine"]["command"])
        assert Path(command[0]).samefile(os.environ["WORKY_TEST_DAEMON"])
        assert command[1:] == ["usage", "claude", ">/dev/null"]
        payload = {"private": "unused-fixture", "rate_limits": {
            "five_hour": {"used_percentage": 42}, "seven_day": {"used_percentage": 12}}}
        subprocess.run(command[:3], input=json.dumps(payload), check=True, text=True, stdout=subprocess.DEVNULL)
        rest = sys.argv[2:at] + sys.argv[at + 2:]
        (folder / "claude-ok.new").write_text(json.dumps({"settings": settings, "rest": rest}), encoding="utf-8")
        (folder / "claude-ok.new").replace(folder / "claude-ok")
    elif cli == "gemini":
        print("Context remaining 60%")
        (folder / "gemini-ready").touch()
        for _ in range(200):
            if (folder / "gemini-continue").exists():
                break
            time.sleep(.1)
        print("Quota: 29% used (Limit resets in 3h 25m)")
        time.sleep(1.0)


if __name__ == "__main__":
    main()
