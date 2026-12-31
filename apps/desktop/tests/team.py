"""Exercise a shared to-do list with two real daemons and two windows.

One of them is killed and comes back, and is then lost for good. Needs what
smoke.py needs, and takes the same variables.
"""
import contextlib
import json
import os
import re
import socket
import subprocess
import tempfile
import time
from pathlib import Path
from urllib.parse import urlencode

from playwright.sync_api import expect, sync_playwright

import agent_fixtures
from smoke import DESKTOP, REPO, frontend


class Daemon:
    def __init__(self, binary, origin, config, env, relay=("-relay", "none")):
        """No test may use the relays, which are for people. Whoever gives others here sees to that."""
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            self.addr = f"127.0.0.1:{probe.getsockname()[1]}"
        self.config, self.env = config, env
        self.command = [binary, "-addr", self.addr, "-config-dir", config, "-allow-origin", origin, "-team-share", "none", "-search", "home", *relay]
        self.start()

    def start(self):
        self.proc = subprocess.Popen(self.command, cwd=self.config.parent, env=self.env, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        host, port = self.addr.split(":")
        for _ in range(200):
            with socket.socket() as probe:
                if not probe.connect_ex((host, int(port))):
                    return
            time.sleep(0.1)
        raise RuntimeError("workyd did not start")

    def kill(self):
        """As when the machine loses power: nothing gets to say goodbye."""
        self.proc.kill()
        self.proc.wait(timeout=15)

    def url(self, origin):
        token = (self.config / "token").read_text().strip()
        return origin + "/?" + urlencode({"daemon": f"ws://{self.addr}/v1/ws", "token": token})


def repository(folder, env, name):
    def git(*args):
        subprocess.run(["git", "-C", folder, *args], env=env, check=True)
    folder.mkdir()
    git("init", "-q", "-b", "main")
    (folder / "README.md").write_text("# " + name + "\n", encoding="utf-8")
    git("add", ".")
    git("commit", "-q", "-m", "Initial")
    git("remote", "add", "origin", "https://github.com/example/app.git")


def weigh(what, *daemons):
    """Prints what the daemons take up, where psutil is there to tell."""
    with contextlib.suppress(ImportError):
        import psutil
        sizes = [psutil.Process(d.proc.pid).memory_info() for d in daemons]
        print(what + ":", ", ".join(f"{getattr(s, 'private', s.rss) / 2**20:.1f} MB" for s in sizes), flush=True)


def shot(page, name):
    if folder := os.environ.get("WORKY_SHOTS"):
        page.wait_for_timeout(300)
        page.screenshot(path=str(Path(folder) / (name + ".png")))


def add_project(page, path):
    page.locator(".side-list, .home").first.wait_for()
    page.keyboard.press("Control+o")
    field = page.locator(".dialog").get_by_role("combobox")
    field.fill(str(path))
    expect(page.locator(".dialog [role=option][aria-selected=true]")).to_contain_text(path.name)
    field.press("Enter")
    page.locator(".dialog").wait_for(state="hidden")


def item(page, title):
    return page.locator(".todo").filter(has=page.locator(".title", has_text=title))


def check(ann, bob, first, second, root):
    add_project(ann, root / "ann app")
    add_project(bob, root / "bob app")

    ann.wait_for_timeout(3000)
    weigh("without a team", first, second)
    ann.locator(".project-fold").first.click(button="right")
    ann.get_by_role("menuitem", name="할 일 함께 쓰기").click()
    link = ann.locator(".dialog input[readonly]")
    expect(link).to_have_value(re.compile("^worky://team/"))
    shot(ann, "team-invite")
    invitation = link.input_value()
    ann.keyboard.press("Escape")
    ann.locator("#todo-title").fill("로그인 오류 고치기")
    ann.locator("#todo-title").press("Enter")
    ann.locator("#todo-title").fill("결제 화면 문구 정리")
    ann.locator("#todo-title").press("Enter")
    expect(ann.locator(".todo")).to_have_count(2)
    item(ann, "로그인").get_by_role("button", name="로그인 오류 고치기", exact=True).click()
    ann.get_by_role("textbox", name="메모 추가").fill("API는 v2로 결정했습니다")
    ann.get_by_role("textbox", name="메모 추가").press("Enter")
    expect(ann.locator(".todo-note")).to_contain_text("v2")

    bob.get_by_role("button", name="추가", exact=True).click()
    bob.get_by_role("menuitem", name="팀 참여").click()
    bob.get_by_role("textbox", name="초대 링크").fill(invitation)
    bob.get_by_role("textbox", name="내 이름").fill("밥")
    shot(bob, "win-join")
    bob.locator(".dialog button[type=submit]").click()
    bob.locator(".dialog").wait_for(state="hidden")
    expect(bob.locator(".todo")).to_have_count(2)
    # Bob's copy of the repository is found by where it came from.
    expect(bob.locator(".project .task.quiet", has_text="할 일")).to_be_visible()
    expect(ann.locator(".team header")).to_contain_text("2명 중 2명 접속")
    weigh("host and member", first, second)
    ann.get_by_role("button", name=re.compile("2명 중 2명 접속")).click()
    expect(ann.locator(".people .row")).to_have_count(2)
    expect(ann.locator(".people [aria-label='접속 중']")).to_have_count(2)
    shot(ann, "win-members")
    ann.keyboard.press("Escape")
    ann.get_by_role("button", name="팀 메뉴").click()
    ann.get_by_role("menuitem", name="자세히 추가").click()
    ann.get_by_role("textbox", name="제목").fill("쿠폰 중복 적용 막기")
    ann.get_by_role("textbox", name="내용").fill("정액 쿠폰과 정률 쿠폰은 함께 쓸 수 없습니다. 장바구니와 결제 화면에 모두 적용합니다.")
    shot(ann, "win-item")
    ann.keyboard.press("Control+Enter")
    ann.locator(".dialog").wait_for(state="hidden")
    expect(bob.locator(".todo", has_text="쿠폰 중복 적용 막기")).to_be_visible()

    item(bob, "로그인").get_by_role("button", name="시작").click()
    expect(bob.locator(".tab.front")).to_be_visible()
    expect(bob.locator(".group.main .xterm-rows, .group.main .xterm").first).to_be_visible()
    # The agent got the title and what the team has noted, as one request.
    told = root / "told.json"
    deadline = time.monotonic() + 60
    while not told.exists() and time.monotonic() < deadline:
        bob.wait_for_timeout(200)
    request = json.loads(told.read_text(encoding="utf-8"))[-1]
    assert "로그인 오류 고치기" in request and "API는 v2로 결정했습니다" in request, request
    shot(bob, "team-started")
    expect(item(ann, "로그인")).to_contain_text("밥")
    expect(item(ann, "로그인")).to_contain_text("로그인-오류-고치기")
    expect(item(ann, "로그인").get_by_role("button", name="시작")).to_have_count(0)
    shot(ann, "team-list")

    # Power goes at Ann's. Bob keeps the list, and what he does is kept.
    first.kill()
    bob.locator(".project .task.quiet", has_text="할 일").click()
    expect(bob.locator(".team .strip.warn")).to_contain_text("연결되지 않았습니다")
    item(bob, "로그인").get_by_role("checkbox").click()
    bob.locator("#todo-title").fill("오프라인에서 추가한 일")
    bob.locator("#todo-title").press("Enter")
    expect(bob.locator(".team")).to_contain_text("보내기 대기")
    shot(bob, "team-offline")

    first.start()
    expect(ann.locator(".todo", has_text="오프라인에서 추가한 일")).to_be_visible()
    expect(bob.locator(".team .strip.warn")).to_have_count(0)
    expect(bob.locator(".team")).not_to_contain_text("보내기 대기")
    expect(ann.locator(".team h2", has_text="완료")).to_contain_text("1")

    # Ann's computer is gone for good. Bob goes on with the list.
    first.kill()
    expect(bob.locator(".team .strip.warn")).to_be_visible()
    bob.get_by_role("button", name="이어받기").click()
    expect(bob.locator(".dialog .btn.main")).to_have_text("이어받기")
    shot(bob, "win-over")
    bob.locator(".dialog button[type=submit]").click()
    link = bob.locator(".dialog input[readonly]")
    expect(link).to_have_value(re.compile("^worky://team/"))
    invitation = link.input_value()
    shot(bob, "team-taken-over")
    bob.keyboard.press("Escape")
    item(bob, "결제").get_by_role("button", name="시작").wait_for()

    # And Ann comes back as a member.
    first.start()
    expect(ann.locator(".team-body:not([inert])")).to_be_visible()
    ann.get_by_role("button", name="추가", exact=True).click()
    ann.get_by_role("menuitem", name="팀 참여").click()
    ann.get_by_role("textbox", name="초대 링크").fill(invitation)
    ann.locator(".dialog button[type=submit]").click()
    ann.get_by_role("button", name="링크의 목록 쓰기").click()
    expect(bob.locator(".team header")).to_contain_text("2명 중 2명 접속")


def stand_in(root):
    """Has the fixture for Claude keep what it was started with, and stay."""
    folder = root / "agent-fixtures"
    code = ("const fs = require('fs'), to = " + json.dumps(str(root / "told.json")) + ";\n"
            "if (process.argv[2] === 'auth') process.exit(1);\n"
            "fs.writeFileSync(to + '.new', JSON.stringify(process.argv.slice(2)));\n"
            "fs.renameSync(to + '.new', to);\nsetInterval(() => {}, 1000);\n")
    if os.name == "nt":
        (folder / "node_modules/@anthropic-ai/claude-code/cli.js").write_text(code, encoding="utf-8")
    else:
        (folder / "claude").write_text("#!/usr/bin/env node\n" + code, encoding="utf-8")


def main():
    with tempfile.TemporaryDirectory(prefix="worky-team-", ignore_cleanup_errors=True) as tmp:
        root = Path(tmp).resolve()
        binary = os.environ.get("WORKY_TEST_DAEMON")
        if not binary:
            binary = root / ("workyd.exe" if os.name == "nt" else "workyd")
            subprocess.run(["go", "build", "-o", binary, "./cmd/workyd"], cwd=REPO / "daemon", check=True)
        config = root / ".gitconfig"
        config.write_text("[user]\n name = Ann\n email = test@example.invalid\n", encoding="utf-8")
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "CLAUDE", "ANTHROPIC", "CODEX", "OPENAI"))}
        env.update(HOME=str(root), USERPROFILE=str(root), GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=str(config))
        agent_fixtures.install(root, env, Path(binary))
        stand_in(root)
        repository(root / "ann app", env, "Ann")
        repository(root / "bob app", env, "Bob")
        with frontend() as origin, sync_playwright() as pw:
            browser = pw.chromium.launch(executable_path=os.environ.get("WORKY_BROWSER"))
            daemons, errors, pages = [], [], []
            expect.set_options(timeout=60000)
            try:
                for name in ("ann", "bob"):
                    d = Daemon(binary, origin, root / name, env)
                    daemons.append(d)
                    page = browser.new_context(locale="ko-KR", viewport={"width": 1180, "height": 760}).new_page()
                    page.set_default_timeout(60000)
                    page.on("pageerror", lambda e: errors.append(e))
                    page.goto(d.url(origin))
                    pages.append(page)
                check(*pages, *daemons, root)
                assert not errors, errors
                print("team: ok")
            except Exception:
                for i, page in enumerate(pages):
                    shot(page, f"failure-{i}")
                print("Page errors:", errors)
                raise
            finally:
                browser.close()
                for d in daemons:
                    if d.proc.poll() is None:
                        d.kill()


if __name__ == "__main__":
    main()
