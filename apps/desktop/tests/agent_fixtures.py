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


def signed_in(own):
    """Who is signed in in Claude's directory, as the fixture keeps it."""
    login = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude") / "fixture-login"
    if login.exists():
        return login, login.read_text(encoding="utf-8")
    return login, own


def talk(settings, usage, rest):
    """A Claude that holds a conversation, which it keeps where Claude does."""
    hooks = settings["hooks"]
    home = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude")
    _, who = signed_in("me@example.com")
    resumed = rest[rest.index("--resume") + 1] if "--resume" in rest else ""
    conversation = resumed or "0a1b2c3d-0000-4000-8000-00000000beef"
    file = home / "projects" / "fixture" / (conversation + ".jsonl")

    def tell(event, **more):
        for group in hooks[event]:
            for hook in group["hooks"]:
                subprocess.run(shlex.split(hook["command"]), text=True, check=False, input=json.dumps(
                    {"hook_event_name": event, "session_id": conversation, "transcript_path": str(file), **more}))

    def status(five, week):
        now = int(time.time())
        subprocess.run(usage, text=True, check=True, stdout=subprocess.DEVNULL, input=json.dumps({"rate_limits": {
            "five_hour": {"used_percentage": five, "resets_at": now + 4980},
            "seven_day": {"used_percentage": week, "resets_at": now + 300000}}}))

    tell("SessionStart", source="resume" if resumed else "startup", model="claude-opus-5-6")
    print("\x1b]0;* Fix the login redirect\x07", end="")
    print(f"Claude Code as {who}")
    if resumed:
        print("> " + file.read_text(encoding="utf-8").strip())
        status(18, 7)
    print("ready", flush=True)
    for line in sys.stdin:
        line = line.strip()
        if line == "/exit":
            return
        if not line:
            continue
        file.parent.mkdir(parents=True, exist_ok=True)
        with file.open("a", encoding="utf-8") as f:
            f.write(line + "\n")
        tell("UserPromptSubmit")
        print("> " + line)
        if line == "limit":
            status(100, 61)
            print("You've hit your limit")
            tell("StopFailure", error="rate_limit")
        else:
            tell("Stop")
        sys.stdout.flush()


def main():
    folder = Path(os.environ["WORKY_FIXTURES"])
    cli = sys.argv[1]
    if cli == "codex":
        assert sys.argv[2:] == ["app-server"]
        assert json.loads(input())["method"] == "initialize"
        print('{"id":1,"result":{}}', flush=True)
        assert json.loads(input())["method"] == "initialized"
        method = json.loads(input())["method"]
        if method == "account/read":
            print(json.dumps({"id": 2, "result": {"account": {"type": "chatgpt", "email": "me@example.com", "planType": "plus"}}}))
            return
        assert method == "account/rateLimits/read"
        print(json.dumps({"id": 2, "result": {"private": "unused-fixture",
              "rateLimits": {"primary": {"usedPercent": 37, "windowDurationMins": 300}}}}))
    elif cli == "claude" and sys.argv[2:3] == ["auth"]:
        login, who = signed_in("me@example.com" if "CLAUDE_CONFIG_DIR" not in os.environ else "")
        if sys.argv[3] == "status":
            print(json.dumps({"loggedIn": bool(who), "email": who, "orgName": "", "subscriptionType": "max" if who else ""}))
            sys.exit(0 if who else 1)
        if sys.argv[3] == "logout":
            login.unlink(missing_ok=True)
            return
        print("Opening browser to sign in…")
        who = input("Paste code here if prompted > ").strip()
        if not who:
            sys.exit(1)
        login.write_text(who, encoding="utf-8")
        print("Login successful.")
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
        if (folder / "claude-talks").exists():
            talk(settings, command[:3], rest)
            return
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
