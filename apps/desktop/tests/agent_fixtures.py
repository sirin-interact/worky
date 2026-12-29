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
    for name in ("claude", "codex", "gemini"):
        if os.name == "nt":
            # Direct tasks on Windows require a native executable or a known
            # npm entry point. Exercise the same safe argument path as a real CLI.
            entry = folder / "node_modules" / {
                "codex": "@openai/codex/bin/codex.js",
                "claude": "@anthropic-ai/claude-code/cli.js",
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
        if name == "edit-2":
            assert "edit-1" in [p["id"] for p in inbox["peers"]]
            assert int(worker("share", "edit-1", "interface", "GET /v2/example")) > 0
        if name == "edit-3":
            assert not inbox["updates"] and not inbox["sent"]
        with open(path, "a", encoding="utf-8", newline="\n") as out:
            out.write("\nVerified " + name + "\n")
        if question:
            answer = worker("wait", question)
            assert answer == "한국어"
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
    if sys.argv[-1].endswith("내보내기 요청 & %PATH%"):
        request = sys.argv[-1]
        assert request.startswith("요청 범위만")
        ctl = os.environ["WORKYD"]

        def call(*args):
            return subprocess.check_output([ctl, *args], encoding="utf-8").strip()

        question = call("ask", "--async", "파일 형식을 선택해 주세요.")
        assert json.loads(call("check", question)) == {"pending": True}
        # The same process does useful work while the decision is still open.
        (folder / "continued").write_text(json.dumps(sys.argv[2:-1]), encoding="utf-8")
        answer = call("wait", question)
        assert answer == "CSV & %PATH%", answer
        (folder / "resumed").write_text(answer, encoding="utf-8")
    elif cli == "codex":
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
