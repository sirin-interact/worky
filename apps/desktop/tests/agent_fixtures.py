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
               CLAUDE_CONFIG_DIR=str(root / ".claude"), CODEX_HOME=str(root / ".codex"),
               PATH=str(folder) + os.pathsep + env["PATH"],
               TEMP=str(folder), TMP=str(folder), TMPDIR=str(folder))
    for name in ("claude", "codex", "agy", "gemini"):
        if os.name == "nt":
            # Direct tasks on Windows require a native executable or a known
            # npm entry point. Exercise the same safe argument path as a real CLI.
            entry = folder / "node_modules" / {
                "codex": "@openai/codex/bin/codex.js",
                "claude": "@anthropic-ai/claude-code/cli.js",
                # Antigravity has no such entry point. This one is never run.
                "agy": "unused/agy.js",
                "gemini": "@google/gemini-cli/dist/index.js",
            }[name]
            entry.parent.mkdir(parents=True, exist_ok=True)
            command = json.dumps([sys.executable, "-u", str(Path(__file__).resolve()), name])
            entry.write_text("const [python,...args] = " + command + ";\n" +
                             "const child = require('node:child_process').spawnSync(python, "
                             "args.concat(process.argv.slice(2)), {stdio: 'inherit'});\n"
                             "process.exit(child.status ?? 1);\n", encoding="utf-8")
            path = folder / (name + ".cmd")
            path.write_text(f'@echo off\n"{sys.executable}" -u "{__file__}" {name} %*\n',
                            encoding="utf-8")
        else:
            path = folder / name
            path.write_text(f'#!/bin/sh\nexec {shlex.quote(sys.executable)} -u '
                            f'{shlex.quote(__file__)} {name} "$@"\n', encoding="utf-8")
            path.chmod(0o700)


def signed_in():
    """Who is signed in in Claude's directory, as the fixture keeps it. The
    user's own is there from the start."""
    home = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude")
    login = home / "fixture-login"
    if login.exists():
        return login, login.read_text(encoding="utf-8")
    return login, "me@example.com" if home.name == ".claude" else ""


def talk(settings, usage, rest):
    """A Claude that holds a conversation, which it keeps where Claude does."""
    hooks = settings["hooks"]
    home = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude")
    _, who = signed_in()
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
    cli = sys.argv[1]
    if "WORKY_ATTEMPT_ID" in os.environ:
        # Only the scoped CLI fixtures in the isolated test repository reach
        # here. Managed workers deliberately do not inherit WORKY_FIXTURES.
        assert cli == "codex" and sys.argv[2] == "exec"
        name = os.environ["WORKY_TASK_ID"]
        path = {"edit-1": "README.md", "edit-2": "guide.md", "edit-3": "faq.md"}[name]
        assert sys.argv[-1] == os.environ["WORKY_TASK"] and path in sys.argv[-1]
        def worker(*args):
            return subprocess.check_output([os.environ["WORKYD"], *args], encoding="utf-8").strip()

        assert "inbox" in sys.argv[-1]
        inbox = json.loads(worker("inbox"))
        question = None
        if name == "edit-1" and "언어 선택" in sys.argv[-1]:
            question = worker("ask", "--async", "문서에 쓸 언어를 골라 주세요.")
        elif name == "edit-1" and "choose the language" in sys.argv[-1]:
            question = worker("ask", "--async", "Which language should the documents be in?")
        if name == "edit-2":
            assert "edit-1" in [p["id"] for p in inbox["peers"]]
            assert int(worker("share", "edit-1", "interface", "GET /v2/example")) > 0
        if name == "edit-3":
            assert not inbox["updates"] and not inbox["sent"]
        with open(path, "a", encoding="utf-8", newline="\n") as out:
            out.write("\nVerified " + name + "\n")
        if question:
            answer = worker("wait", question)
            assert answer == ("한국어" if "언어 선택" in sys.argv[-1] else "English"), answer
            update, = json.loads(worker("inbox"))["updates"]
            assert (update["from"], update["topic"], update["state"]) == ("edit-2", "interface", "fetched")
            with open(path, "a", encoding="utf-8", newline="\n") as out:
                out.write(answer + "\n")
                out.write(update["message"] + "\n")
            worker("ack", str(update["seq"]), "applied")
            assert not json.loads(worker("inbox"))["updates"]
        subprocess.run(["git", "add", "--", path], check=True)
        subprocess.run(["git", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid",
                        "-c", "commit.gpgsign=false", "commit", "-m", name], check=True)
        return
    folder = Path(os.environ["WORKY_FIXTURES"])
    if sys.argv[-1].endswith(("내보내기 요청 & %PATH%", "the export & %PATH%")):
        request = sys.argv[-1]
        assert request.startswith(("요청 범위만", "Do only what is asked"))
        ctl = os.environ["WORKYD"]

        def call(*args):
            return subprocess.check_output([ctl, *args], encoding="utf-8").strip()

        question = call("ask", "--async", "파일 형식을 선택해 주세요." if "요청" in request else "Which format should the files have?")
        assert json.loads(call("check", question)) == {"pending": True}
        # The same process does useful work while the decision is still open.
        (folder / "continued").write_text(json.dumps(sys.argv[2:-1]), encoding="utf-8")
        answer = call("wait", question)
        assert answer == "CSV & %PATH%", answer
        (folder / "resumed").write_text(answer, encoding="utf-8")
    elif cli == "codex":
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
        login, who = signed_in()
        if sys.argv[3] == "status":
            print(json.dumps({"loggedIn": bool(who), "email": who, "orgName": "", "subscriptionType": "max" if who else ""}))
            sys.exit(0 if who else 1)
        if sys.argv[3] == "logout":
            login.unlink(missing_ok=True)
            return
        print("Opening browser to sign in…")
        if (Path(os.environ["WORKY_FIXTURES"]) / "says-little").exists():
            who = input("? ").strip()
        else:
            print("If the browser didn't open, visit: https://claude.example/oauth/authorize?code=true&client_id=" + "0123456789abcdef" * 8 + "&state=fixture")
            while (who := input("Paste code here if prompted > ").strip()) == "wrong":
                print("Invalid code. Please make sure the full code was copied.")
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
    elif cli == "agy" and sys.argv[2:] == ["--no-server", "usage", "--json"]:
        # Slower than the others, which must not wait for it.
        time.sleep(1.5)
        print(json.dumps({"response": "unused-fixture", "command": {"name": "usage", "data": {"groups": [{"buckets": [
            {"id": "gemini-weekly", "window": "weekly", "remaining_fraction": .82},
            {"id": "gemini-5h", "window": "5h", "remaining_fraction": .36}]}]}}}))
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
