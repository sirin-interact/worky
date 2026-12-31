"""Exercise the built UI with real local servers and disposable Git worktrees.

Run after pnpm --filter @worky/desktop build. Requires Python 3.11+ and
Playwright with Chromium. WORKY_BROWSER can specify a browser executable.
WORKY_TEST_DAEMON can point at the workyd binary from a package.
"""
import base64
import contextlib
import functools
import http.server
import json
import os
import shutil
import socket
import struct
import subprocess
import tempfile
import threading
import time
import wave
import zlib
from pathlib import Path
from urllib.parse import urlencode

from playwright.sync_api import expect, sync_playwright

import agent_fixtures

DESKTOP = Path(__file__).resolve().parents[1]
REPO = DESKTOP.parents[1]


class Static(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *args):
        # The URL of the test web client contains an ephemeral local token.
        pass


@contextlib.contextmanager
def frontend():
    handler = functools.partial(Static, directory=str(DESKTOP / "dist"))
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}"
        finally:
            server.shutdown()
            thread.join()


@contextlib.contextmanager
def daemon(binary, origin, config, env):
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        addr = f"127.0.0.1:{probe.getsockname()[1]}"
    proc = subprocess.Popen(
        [binary, "-addr", addr, "-config-dir", config, "-allow-origin", origin, "-team-share", "none", "-relay", "none", "-search", "home"],
        cwd=config.parent, env=env, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    try:
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline and proc.poll() is None:
            with socket.socket() as probe:
                if not probe.connect_ex(("127.0.0.1", int(addr.split(":")[1]))):
                    break
            time.sleep(0.1)
        else:
            raise RuntimeError("workyd did not start")
        yield addr, (config / "token").read_text().strip()
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=15)


def listen(page):
    """Collects what the page's daemons send it in binary frames."""
    heard = bytearray()

    def add(payload):
        if isinstance(payload, bytes):
            heard.extend(payload)

    page.on("websocket", lambda ws: ws.on("framereceived", add))
    return heard


def check(page, root, env, heard):
    source = root / "source"
    checkout = root / "한글 작업"
    source.mkdir()

    def git(directory, *args):
        return subprocess.check_output(
            ["git", "-C", directory, *args], env=env, encoding="utf-8"
        ).strip()

    git(source, "init", "-q", "-b", "main")
    (source / "README.md").write_text("# Worky\n\n## Tests\n", encoding="utf-8")
    (source / "one.ts").write_bytes(b"// first\r\n")
    original = b"\xef\xbb\xbf" + ("// 한글 파일" * 48 + "\r\n").encode() * 960
    assert len(original) > 512 * 1024
    (source / "big.txt").write_bytes(original)
    git(source, "add", ".")
    git(source, "commit", "-q", "-m", "Initial")

    bare = root / "검증용 원격.git"
    git(root, "init", "--bare", "-q", "-b", "main", str(bare))
    git(source, "remote", "add", "origin", str(bare))
    git(source, "push", "-q", "-u", "origin", "main")

    def button(name):
        return page.get_by_role("button", name=name, exact=True)

    def click(name):
        button(name).first.click()

    def menu(name):
        page.get_by_role("menu").get_by_role("menuitem", name=name, exact=True).click()

    def submit():
        page.locator(".dialog button[type=submit]").click()
        page.locator(".dialog").wait_for(state="hidden")

    def chip(name):
        return page.locator(".chip[aria-label^='" + name + "']")

    def agent_list(name):
        """The list of what an agent is started with, with that agent in it."""
        page.locator(".popover").get_by_role("radio", name=name, exact=True).click()
        return page.locator(".popover")

    listed = page.locator(".popover.for-commits")

    def sync():
        """Opens the list under the name of the branch."""
        click("변경 사항") if page.locator(".branch-line").count() == 0 else None
        page.locator(".branch-line button").first.click()
        # Its last button is the main one.
        expect(listed.locator(".btn").last).to_be_enabled()

    def act(name):
        expect(listed.locator(".btn").last).to_have_text(name)
        listed.locator(".btn").last.click()

    def files():
        if page.locator("#file-query").count() == 0:
            click("파일")

    def pick(name):
        files()
        page.locator(f'.node[title="{name}"]').click()

    def edit(name, text):
        pick(name)
        page.locator(".cm-content").click()
        page.keyboard.press("Control+End")
        page.keyboard.insert_text(text)
        page.locator(".tab.front .tab-close.dirty").wait_for()

    def notice(text):
        expect(page.locator(".notice")).to_contain_text(text)

    page.locator(".home-row:not([disabled])").first.wait_for()
    page.keyboard.press("Control+,")
    nav = page.locator(".side nav .row")
    expect(nav).to_have_count(8)
    for language, title in [("English", "General"), ("한국어", "일반")]:
        button(language).click()
        expect(page.locator(".settings h1")).to_have_text(title)
        for width, height in [(720, 480), (1366, 840)]:
            page.set_viewport_size({"width": width, "height": height})
            for index in range(8):
                nav.nth(index).click()
                assert page.locator(".settings .sheet").evaluate(
                    "el => el.scrollWidth <= el.clientWidth + 1"
                ), (language, width, index)
        nav.first.click()
    nav.nth(5).click()
    # Connecting devices has a test of its own. Nothing is open to others here.
    expect(page.get_by_role("heading", name="이 컴퓨터에 들어올 수 있는 기기")).to_be_visible()
    expect(button("링크 만들기")).to_be_enabled()
    # The one there is for the relay, without which the tests are started.
    expect(page.get_by_role("switch")).to_have_count(1)
    expect(page.get_by_role("switch", name="다른 네트워크에서 접속")).to_be_disabled()
    click("기기 추가")
    page.get_by_label("링크", exact=True).fill("192.0.2.7:7433")
    expect(page.locator(".dialog [role=alert]")).to_have_text("기기 링크가 아닙니다")
    page.keyboard.press("Escape")
    expect(page.locator(".setting").first.locator(".setting-row")).to_have_count(1)
    page.keyboard.press("Escape")
    print("Settings in both languages passed")

    line = page.locator(".dialog").get_by_role("combobox")
    options = page.locator(".dialog [role=option]")

    def option(name):
        return options.filter(has_text=name)

    def enter(expected):
        """Enter does what the row says that is chosen."""
        expect(page.locator(".dialog [role=option][aria-selected=true]")).to_contain_text(expected)
        line.press("Enter")

    page.keyboard.press("Control+o")
    expect(line).to_be_focused()
    option("새 저장소 만들기").click()
    line.fill("새:프로젝트")
    if os.name == "nt":
        expect(page.locator(".dialog [role=alert]")).to_contain_text("쓸 수 없는 이름")
    line.fill("새 프로젝트")
    option("기본 브랜치 바꾸기").click()
    line.fill("trunk")
    enter("trunk")
    expect(line).to_have_value("새 프로젝트")
    expect(option("만들기").first).to_contain_text("trunk")
    option("기본 브랜치 바꾸기").click()
    line.fill("main")
    line.press("Enter")
    enter("만들기~/새 프로젝트")
    page.locator(".dialog").wait_for(state="hidden")
    assert (root / "새 프로젝트" / ".git").is_dir()
    sync()
    act("원격 추가…")
    expect(page.get_by_label("이름", exact=True)).to_have_value("origin")
    address = page.get_by_label("주소", exact=True)
    expect(address).to_be_focused()
    address.fill("not an address")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("사용할 수 없는 주소")
    expect(page.locator(".dialog button[type=submit]")).to_be_disabled()
    address.fill(str(bare))
    submit()
    notice("origin 원격을 추가했습니다")
    assert Path(git(root / "새 프로젝트", "remote", "get-url", "origin")).samefile(bare)
    # The list is there again, with the new one in it.
    expect(chip("원격")).to_contain_text("origin/main")
    page.keyboard.press("Escape")
    expect(listed).to_have_count(0)
    # The way over "저장소 복제…", to a place and a name of its own.
    page.keyboard.press("Control+o")
    line.press("ArrowUp")
    line.press("ArrowUp")
    enter("저장소 복제")
    line.fill("ftp://no")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("HTTPS나 SSH")
    line.fill(str(bare))
    expect(option("복제~/검증용 원격")).to_have_count(1)
    expect(page.locator(".dialog [role=alert]")).to_have_count(0)
    option("다른 위치에 복제").click()
    line.fill(str(source))
    expect(option("복제").first).to_contain_text("~/source/검증용 원격")
    line.fill(str(checkout))
    enter("복제~/한글 작업")
    page.locator(".dialog").wait_for(state="hidden")
    pick("README.md")
    expect(page.locator(".md-body h1")).to_have_text("Worky")
    page.keyboard.press("Control+Shift+n")
    branch = page.get_by_role("combobox", name="브랜치")
    expect(branch).to_be_focused()
    # The main branch is there at first, and opens one more agent where it is.
    expect(branch).to_have_value("main")
    expect(page.locator(".chips")).to_contain_text("기존 브랜치")
    expect(page.locator(".dialog [role=option], .dialog [role=alert]")).to_have_count(0)
    branch.press("Enter")
    page.locator(".dialog").wait_for(state="hidden")
    expect(page.locator(".task[aria-current]")).to_contain_text("main")
    expect(page.get_by_label("작업 요청", exact=True)).to_be_focused()
    expect(page.locator(".md-body")).to_have_count(0)
    page.locator(".tab", has_text="README.md").locator(".tab-main").click()
    expect(page.locator(".md-body h1")).to_have_text("Worky")
    assert git(checkout, "worktree", "list", "--porcelain").count("worktree ") == 1
    page.keyboard.press("Control+Shift+n")
    chip("에이전트").click()
    sizes = set()
    for agent in ("Codex CLI", "Antigravity CLI", "Gemini CLI", "터미널", "Claude Code"):
        page.locator(".popover").get_by_role("radio", name=agent, exact=True).click()
        box = page.locator(".popover").bounding_box()
        sizes.add((round(box["x"]), round(box["y"]), round(box["width"]), round(box["height"])))
    assert len(sizes) == 1, sizes
    # Escape closes the list alone, and the focus goes back to what opened it.
    page.keyboard.press("Escape")
    expect(page.locator(".popover")).to_have_count(0)
    expect(chip("에이전트")).to_be_focused()
    # A branch that is there is offered, and a name Git does not take is not.
    git(checkout, "branch", "feat/there")
    chip("프로젝트").click()
    page.get_by_role("menuitemradio", name="새 프로젝트").click()
    # Without a commit there is only the branch that it starts with.
    expect(button("열기")).to_be_enabled()
    branch.fill("feat/first")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("첫 커밋")
    chip("프로젝트").click()
    page.get_by_role("menuitemradio", name=checkout.name).click()
    branch.fill("feat..x")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("쓸 수 없는 브랜치 이름")
    expect(button("만들기")).to_be_disabled()
    branch.fill("feat")
    rows = page.locator(".dialog [role=option]")
    expect(rows).to_have_count(2)
    expect(rows.first).to_contain_text("새 브랜치")
    expect(button("만들기")).to_be_enabled()
    branch.press("ArrowDown")
    expect(rows.nth(1)).to_have_attribute("aria-selected", "true")
    branch.press("Enter")
    expect(branch).to_have_value("feat/there")
    expect(page.locator(".chips")).to_contain_text("기존 브랜치")
    branch.fill("feat/smoke")
    expect(rows).to_have_count(0)
    branch.press("Enter")
    page.locator(".dialog").wait_for(state="hidden")
    task = page.locator(".task[aria-current]")
    expect(task).to_contain_text("feat/smoke")
    assert "feat/smoke" in git(checkout, "worktree", "list", "--porcelain")
    # The task opens with an empty line. Without a request, what is picked just opens.
    request = page.get_by_label("작업 요청", exact=True)
    expect(request).to_be_focused()
    expect(request).to_have_value("")
    expect(chip("에이전트")).to_contain_text("Claude")
    chip("에이전트").click()
    # What Codex's own settings say is shown as what it will use.
    options = agent_list("Codex CLI")
    expect(chip("에이전트")).to_contain_text("Codex · GPT-7 · low")
    expect(options.get_by_role("radio", name="기본 모델")).to_contain_text("GPT-7")
    expect(options.get_by_role("radio", name="low", exact=True)).to_have_attribute("aria-checked", "true")
    agent_list("터미널")
    page.keyboard.press("Escape")
    request.fill("not for a shell")
    expect(page.locator(".say-foot")).to_contain_text("요청을 보낼 수 없는")
    expect(page.locator(".say button")).to_be_disabled()
    request.fill("")
    request.press("Enter")
    page.locator(".xterm-screen").first.wait_for()

    # What a program puts out while the window is minimised arrives when the
    # terminal is seen again, and not before.
    def hide(hidden):
        page.evaluate("""hidden => {
            Object.defineProperty(document, "hidden", { configurable: true, value: hidden });
            document.dispatchEvent(new Event("visibilitychange"));
        }""", hidden)

    page.locator(".group.main .xterm-helper-textarea").focus()
    page.keyboard.insert_text("sleep 3; echo late-$((40+2))")
    page.keyboard.press("Enter")
    page.wait_for_timeout(1000)
    hide(True)
    page.wait_for_timeout(4000)
    assert b"late-42" not in heard
    hide(False)
    deadline = time.monotonic() + 30
    while b"late-42" not in heard and time.monotonic() < deadline:
        page.wait_for_timeout(200)
    assert b"late-42" in heard
    task.click(button="right")
    menu("이름 바꾸기")
    # In the list, in place of the name. Escape leaves it as it was.
    name = task.get_by_label("이름", exact=True)
    expect(name).to_be_focused()
    page.keyboard.type("nothing")
    page.keyboard.press("Escape")
    expect(name).to_have_count(0)
    expect(task).to_be_focused()
    expect(task).not_to_contain_text("nothing")
    task.click(button="right")
    menu("이름 바꾸기")
    name.fill("연기 시험")
    name.press("Enter")
    expect(name).to_have_count(0)
    expect(task).to_contain_text("연기 시험")
    task.click(button="right")
    menu("작업 삭제")
    # Enter alone does not delete anything.
    expect(page.locator(".dialog .btn.del")).to_have_text("삭제")
    page.keyboard.press("Enter")
    page.locator(".dialog").wait_for(state="hidden")
    task.click(button="right")
    menu("작업 삭제")
    submit()
    expect(page.locator(".task", has_text="연기 시험")).to_have_count(0)
    assert "feat/smoke" not in git(checkout, "worktree", "list", "--porcelain")
    # Worktrees that another tool made stay folded until they are used.
    project = page.locator(".project", has=button(f"{checkout.name} 새 작업"))
    for name in ("one", "two"):
        git(checkout, "worktree", "add", "-q", "-b", f"tool/{name}", str(root / "others" / name))
    others = project.get_by_role("button", name="다른 워크트리")
    expect(others).to_have_text("다른 워크트리 2개")
    expect(project.locator(".task", has_text="tool/")).to_have_count(0)
    others.click()
    expect(project.locator(".task", has_text="tool/")).to_have_count(2)
    project.locator(".task", has_text="tool/one").click()
    expect(others).to_have_text("다른 워크트리 1개")
    others.click()
    expect(project.locator(".task", has_text="tool/")).to_have_count(1)
    # The main worktree stands under the tasks.
    project.locator(".task", has_text="main").click()
    expect(project.locator(".task", has_text="tool/one")).to_have_count(1)
    for name in ("one", "two"):
        git(checkout, "worktree", "remove", str(root / "others" / name))
    expect(others).to_have_count(0)
    expect(project.locator(".task", has_text="tool/")).to_have_count(0)
    page.locator(".md-body h1").wait_for()
    print("Initialization, local clone, Markdown and tasks passed")

    (source / "README.md").write_text("# Worky remote\n", encoding="utf-8")
    git(source, "commit", "-am", "Remote update", "-q")
    git(source, "push", "-q", "origin", "main")
    sync()
    expect(listed).to_contain_text("최신 상태입니다")
    act("원격에서 가져오기")
    expect(listed.locator(".log")).to_contain_text("Remote update")
    assert git(checkout, "rev-parse", "HEAD") != git(bare, "rev-parse", "main")
    # Enter does what there is to do.
    expect(listed.locator(".btn").last).to_have_text("커밋 1개 풀 받기")
    act("커밋 1개 풀 받기")
    notice("풀했습니다")
    expect(listed).to_have_count(0)
    assert git(checkout, "rev-parse", "HEAD") == git(bare, "rev-parse", "main")
    expect(page.locator(".md-body h1")).to_have_text("Worky remote")
    print("Remote setup, fetch and fast-forward with a live document passed")

    (source / "two.txt").write_text("two\n", encoding="utf-8")
    git(source, "add", ".")
    git(source, "commit", "-q", "-m", "One more")
    git(source, "push", "-q", "origin", "main")
    sync()
    act("원격에서 가져오기")
    expect(listed.locator(".btn").last).to_have_text("커밋 1개 풀 받기")
    page.keyboard.press("Escape")
    edit("big.txt", "끝")
    edit("one.ts", "// local")
    click("변경 사항")
    click("풀 1")
    expect(listed).to_contain_text("저장하지 않은")
    expect(listed.locator(".btn").last).to_be_disabled()
    page.keyboard.press("Escape")
    page.keyboard.press("Control+Shift+s")
    expect(page.locator(".tab-close.dirty")).to_have_count(0)
    assert (checkout / "big.txt").read_bytes() == original + "끝".encode()
    assert (checkout / "one.ts").read_bytes() == b"// first\r\n// local"
    edit("one.ts", " change")
    page.keyboard.press("Control+w")
    submit()
    assert (checkout / "one.ts").read_bytes().endswith(b"// local change")

    (checkout / "scrap.txt").write_text("scrap\n", encoding="utf-8")
    click("변경 사항")
    page.locator('.change-main[title="scrap.txt"]').hover()
    click("scrap.txt 파일 삭제")
    submit()
    expect(page.locator('.change-main[title="scrap.txt"]')).to_have_count(0)
    assert not (checkout / "scrap.txt").exists()
    page.locator('.change-main[title="one.ts"]').click()
    expect(page.locator(".diff-row.added")).to_contain_text("local change")
    page.locator(".review-foot").get_by_role("button", name="스테이징").click()
    expect(page.locator(".change .name").first).to_have_text("one.ts")
    page.wait_for_function("document.querySelector('.list section .heading')?.textContent.startsWith('스테이징됨')")
    assert git(checkout, "diff", "--cached", "--name-only") == "one.ts"
    page.get_by_label("커밋 메시지", exact=True).fill("Scoped commit")
    page.locator(".commit button").click()
    notice("커밋을 완료했습니다")
    assert git(checkout, "log", "-1", "--pretty=%s") == "Scoped commit"
    # Both sides have a commit now. The list leads to a terminal, and runs nothing.
    head = git(checkout, "rev-parse", "HEAD")
    click("동기화")
    expect(listed.locator(".log > div")).to_have_count(2)
    expect(listed).to_contain_text("양쪽에 서로 다른 커밋이 있습니다")
    act("터미널에서 병합")
    page.locator(".dock .xterm-screen").wait_for()
    expect(page.locator(".dock .xterm-helper-textarea")).to_be_focused()
    page.wait_for_timeout(500)
    assert git(checkout, "rev-parse", "HEAD") == head
    page.keyboard.press("Control+`")
    expect(page.locator(".dock")).to_have_count(0)
    git(checkout, "merge", "-q", "--no-edit", "origin/main")
    click("새로 고침")
    # With nothing to decide it goes at once.
    click("푸시 2")
    expect(listed).to_have_count(0)
    notice("푸시했습니다")
    assert git(checkout, "rev-parse", "HEAD") == git(bare, "rev-parse", "main")
    print("Unsaved files, discarding, reviewing, committing and pushing passed")

    edit("one.ts", "// pending")
    external = b"// external edit\r\n"
    (checkout / "one.ts").write_bytes(external)
    page.locator(".file-strip").wait_for()
    click("비교")
    expect(page.locator(".diff-row.removed").first).to_contain_text("external edit")
    expect(page.locator(".diff-row.added").last).to_contain_text("pending")
    page.keyboard.press("Control+w")
    page.locator(".dialog button[type=submit]").click()
    expect(page.locator(".dialog .wrong")).to_contain_text("저장하지 못한 파일")
    click("저장 안 함")
    assert (checkout / "one.ts").read_bytes() == external
    print("UTF-8, CRLF, large save and conflict recovery passed")

    samples(checkout)
    (checkout / "clip.webm").write_bytes(base64.b64decode(page.evaluate(CLIP)))
    click("새로 고침") if button("새로 고침").count() else None
    files()
    for name, seen in [("shape.svg", ".picture img"), ("dot.png", ".picture img"), ("cells.csv", ".table-body .table-row"),
                       ("study.ipynb", ".cell .code"), ("tone.wav", ".media audio"), ("face.woff2", ".font p")]:
        page.locator(f'.node[title="{name}"]').click()
        page.locator(seen).first.wait_for()
        if seen.endswith("img"):
            page.wait_for_function("document.querySelector('.picture img')?.naturalWidth > 0")
        page.keyboard.press("Control+w")
    page.locator('.node[title="study.ipynb"]').click()
    here = page.url
    with page.expect_popup() as popup:
        page.locator(".notebook a").click()
    popup.value.close()
    assert page.url == here, "a link took the app's window away"
    page.locator('.node[title="clip.webm"]').click()
    page.wait_for_function("document.querySelector('.media video')?.videoWidth === 64")
    assert page.evaluate("document.querySelector('.media video').play().then(() => true)")
    page.locator('.node[title="paper.pdf"]').click()
    # A browser without a PDF viewer gets a note instead.
    shown = "iframe.page[src^='blob:']" if page.evaluate("navigator.pdfViewerEnabled") else ".viewer-problem"
    page.locator(shown).wait_for()
    page.locator('.node[title="cells.csv"]').click()
    # A quoted comma stays in its cell, and only the rows in sight are drawn.
    expect(page.locator(".table-body .table-row").first).to_contain_text("a, b")
    assert page.locator(".table-body .table-row").count() < 200
    page.locator('.node[title="data.json"]').click()
    page.locator(".cm-content").wait_for()
    click("미리보기")
    expect(page.locator(".json")).to_contain_text("workspace")
    page.locator('.node[title="page.html"]').click()
    page.locator(".cm-content").wait_for()
    click("미리보기")
    frame = page.frame_locator("iframe.page")
    expect(frame.locator("h1")).to_have_text("Page")
    # The page brought its style, and its script did not run.
    assert frame.locator("h1").evaluate("el => getComputedStyle(el).color") == "rgb(1, 2, 3)"
    assert not page.evaluate("window.ran")
    # What is written on a Markdown page goes into its text, and the rest of the text stays as it was.
    page.locator('.node[title="note.md"]').click()
    page.locator(".md-body p").first.click()
    page.keyboard.press("End")
    page.keyboard.type(" and more")
    page.locator(".md-body input[type=checkbox]").click()
    page.locator(".tab.front .tab-close.dirty").wait_for()
    page.keyboard.press("Control+s")
    expect(page.locator(".tab-close.dirty")).to_have_count(0)
    assert (checkout / "note.md").read_text(encoding="utf-8") == "# Note\n\nfirst $E[X]>0$ line\nsecond and more\n\n* [x] box\n\nLast.\n"
    click("나란히 보기")
    page.locator(".md-body p").last.click()
    page.keyboard.press("End")
    page.keyboard.type(" Both.")
    expect(page.locator(".cm-content")).to_contain_text("Last. Both.")
    page.locator(".cm-content").click()
    page.keyboard.press("Control+End")
    page.keyboard.type("\n## From the source\n")
    expect(page.locator(".md-body h2")).to_have_text("From the source")
    page.keyboard.press("Control+s")
    expect(page.locator(".tab-close.dirty")).to_have_count(0)
    click("미리보기")
    print("Previews of documents, pictures, tables, data, notebooks, video, sound, fonts, PDF and pages passed")

    fixtures = root / "agent-fixtures"

    def wait_for_file(name):
        for _ in range(180):
            if (fixtures / name).is_file():
                return
            page.wait_for_timeout(100)
        raise AssertionError("Agent fixture did not respond: " + name)

    def agents():
        page.keyboard.press("Control+,")
        nav.nth(4).click()

    # What an agent has used shows without being asked for, as far as it is known.
    expect(page.locator(".quota.codex")).to_contain_text("37%")
    expect(page.locator(".quota.claude.none")).to_have_count(1)
    # What is left of Antigravity's 5 hours is 36%.
    expect(page.locator(".quota.agy")).to_contain_text("64%")
    page.locator(".quota.codex").click()
    expect(page.locator(".usage")).to_contain_text("37%")
    page.keyboard.press("Escape")
    expect(page.locator(".usage")).to_have_count(0)
    agents()
    for label in ("Claude Code", "Codex CLI", "Gemini CLI"):
        row = page.locator(".agent-entry > button").filter(has_text=label)
        # Check the detected path before launching any external process.
        assert Path(row.locator("small").inner_text()).resolve().parent == fixtures
        row.click()
        expect(page.get_by_role("switch", name=f"{label} 사용량 표시")).to_be_checked()
    # Antigravity is started the same way.
    agy = page.locator(".agent-entry > button").filter(has_text="Antigravity CLI")
    assert Path(agy.locator("small").inner_text()).resolve().parent == fixtures
    agy.click()
    expect(page.get_by_role("textbox", name="Antigravity CLI 실행 명령")).to_be_visible()
    expect(page.get_by_role("switch", name="Antigravity CLI 사용량 표시")).to_be_checked()
    # An agent that is removed or installed meanwhile is noticed. Gemini CLI is
    # only offered where it is.
    program = next(fixtures.glob("gemini*"))
    away = root / program.name
    program.rename(away)
    page.evaluate("dispatchEvent(new Event('focus'))")
    expect(row).to_have_count(0)
    away.rename(program)
    page.evaluate("dispatchEvent(new Event('focus'))")
    expect(row).to_contain_text("agent-fixtures")
    page.keyboard.press("Escape")

    click("새 탭")
    menu("옵션 바꿔서 열기…")
    options = agent_list("Claude Code")
    options.get_by_role("radio", name="high", exact=True).click()
    options.get_by_role("switch", name="Fast").click()
    expect(options.locator("code")).to_contain_text("--effort high")
    options.get_by_role("radio", name="Opus", exact=True).click()
    options.get_by_role("button", name="열기", exact=True).click()
    expect(options).to_have_count(0)
    wait_for_file("claude-ok")
    arguments = json.loads((fixtures / "claude-ok").read_text(encoding="utf-8"))
    assert arguments["rest"] == ["--model", "opus", "--effort", "high"], arguments
    assert arguments["settings"]["fastMode"] is True, arguments
    page.locator(".strip.in-sheet").wait_for()
    (fixtures / "claude-ok").unlink()
    click("다시 실행")
    wait_for_file("claude-ok")
    click("새 탭")
    expect(page.get_by_role("menuitem", name="Claude Code")).to_contain_text("Opus · high · fast")
    page.keyboard.press("Escape")
    agents()
    expect(page.locator(".agent-entry").first).to_contain_text("42%")
    expect(page.locator(".agent-entry").first).to_contain_text("12%")
    page.keyboard.press("Escape")
    data = (root / ".worky/usage/claude.json").read_text(encoding="utf-8")
    assert "unused-fixture" not in data
    assert not (root / ".claude/settings.json").exists()
    click("새 탭")
    page.get_by_role("menuitem", name="Gemini CLI").click()
    wait_for_file("gemini-ready")
    page.locator(".xterm-screen").first.wait_for()
    page.wait_for_timeout(650)
    expect(page.locator(".quota.gemini")).to_have_count(0)
    (fixtures / "gemini-continue").touch()
    expect(page.locator(".quota.gemini")).to_contain_text("29%")
    expect(page.locator(".quota.codex")).to_contain_text("37%")
    expect(page.locator(".quota.claude")).to_contain_text("42%")
    assert not (root / ".worky/usage/gemini.json").exists()
    assert not list(fixtures.glob("worky-claude-*.json"))
    assert "unused-fixture" not in page.evaluate("JSON.stringify(localStorage)")
    print("Agent options, restarting, status-line handoff, screen limits and usage isolation passed")

    # A second account of Claude: signing in, a project of its own, going on
    # with a conversation there, and removing it. Nobody's own files change.
    (fixtures / "claude-talks").touch()

    def shot(name):
        if folder := os.environ.get("WORKY_SHOTS"):
            page.wait_for_timeout(400)
            page.screenshot(path=str(Path(folder) / (name + ".png")))

    def accounts():
        return page.locator(".setting").filter(has=page.get_by_role("heading", name="계정", exact=True))

    def say(text):
        page.locator(".group.main .xterm-helper-textarea").focus()
        page.keyboard.insert_text(text)
        page.keyboard.press("Enter")

    agents()
    expect(accounts()).to_contain_text("me@example.com")
    expect(accounts()).to_contain_text("Max")
    click("계정 추가")
    menu("Claude Code")
    # The address and the question for a code are read from what the agent says.
    address = page.locator(".dialog").get_by_label("주소", exact=True)
    code = page.locator(".dialog").get_by_label("코드", exact=True)
    expect(address).to_have_value("https://claude.example/oauth/authorize?code=true&client_id=" + "0123456789abcdef" * 8 + "&state=fixture")
    expect(code).to_be_focused()
    expect(page.locator(".xterm")).to_have_count(0)
    shot("sign-in")
    click("주소 복사")
    assert page.evaluate("navigator.clipboard.readText()") == address.input_value()
    code.fill("wrong")
    click("확인")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("코드가 맞지 않습니다")
    expect(code).to_have_value("")
    # The terminal is one step away, and it is the same session.
    click("터미널로 보기")
    page.locator(".sign-in .xterm-helper-textarea").wait_for(state="attached")
    page.wait_for_timeout(1500)
    shot("sign-in-terminal")
    page.locator(".sign-in .xterm-helper-textarea").focus()
    page.keyboard.press("Enter")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("로그인하지 못했습니다")
    # One that says nothing to go by is shown as it is.
    (fixtures / "says-little").touch()
    click("다시 시도")
    page.locator(".sign-in .xterm-helper-textarea").wait_for(state="attached")
    page.keyboard.press("Escape")
    page.locator(".dialog").wait_for(state="hidden")
    (fixtures / "says-little").unlink()
    expect(accounts()).not_to_contain_text("새 계정")
    click("계정 추가")
    menu("Claude Code")
    code.fill("work@example.com")
    code.press("Enter")
    page.locator(".dialog").wait_for(state="hidden")
    expect(accounts()).to_contain_text("work@example.com")
    accounts().get_by_role("button", name="work@example.com 메뉴").click()
    menu("이름 바꾸기")
    accounts().get_by_label("이름", exact=True).fill("회사")
    page.keyboard.press("Enter")
    expect(accounts().get_by_label("이름", exact=True)).to_have_count(0)
    expect(accounts()).to_contain_text("회사")
    shot("accounts")
    page.keyboard.press("Escape")

    def claude_tab():
        click("새 탭")
        page.get_by_role("menuitem", name="Claude Code").click()

    account = page.locator(".foot .account")
    claude_tab()
    expect(account).to_contain_text("me@example.com")
    page.wait_for_timeout(3500)
    say("limit")
    limit = page.locator(".strip.warn").filter(has_text="사용 한도")
    expect(limit).to_contain_text("me@example.com")
    expect(limit).to_contain_text("뒤 초기화")
    page.wait_for_timeout(2500)
    shot("limit")
    limit.get_by_role("button", name="다른 계정으로 이어 가기").click()
    expect(page.get_by_role("menuitemradio", name="me@example.com")).to_contain_text("100%")
    shot("move")
    page.get_by_role("menuitemradio", name="회사").click()
    expect(account).to_contain_text("회사")
    expect(limit).to_have_count(0)
    page.wait_for_timeout(3500)
    shot("moved")

    # Text that was not sent is asked about, and the answer can be no.
    page.locator(".group.main .xterm-helper-textarea").focus()
    page.keyboard.insert_text("half a sentence")
    # Claude counts as busy until it has started and its output has stopped,
    # which takes longer on a machine that has other things to do.
    for _ in range(20):
        page.wait_for_timeout(2500)
        account.click()
        page.get_by_role("menuitemradio", name="me@example.com").click()
        expect(page.locator(".dialog")).to_contain_text("보내지 않은 글은 사라집니다")
        if "하던 일을 멈출까요?" not in page.locator(".dialog").inner_text():
            break
        page.locator(".dialog footer").get_by_role("button", name="취소").click()
        expect(page.locator(".dialog")).to_have_count(0)
    expect(page.locator(".dialog")).to_contain_text("보내지 않은 글을 버릴까요?")
    shot("unsent")
    page.locator(".dialog footer").get_by_role("button", name="취소").click()
    expect(account).to_contain_text("회사")
    page.keyboard.press("Control+Backspace")

    # The project gets the account from now on, and a new session with it.
    page.keyboard.press("Control+,")
    nav.nth(1).click()
    project = page.locator(".setting-row").filter(has_text="~/한글 작업")
    project.locator("[title='계정']").click()
    page.get_by_role("menuitemradio", name="회사").click()
    expect(project).to_contain_text("회사")
    shot("project")
    page.keyboard.press("Escape")
    click("새 탭")
    menu("옵션 바꿔서 열기…")
    options = agent_list("Claude Code")
    options.get_by_role("button", name="계정: 회사").click()
    shot("options")
    page.get_by_role("menuitemradio", name="me@example.com").click()
    expect(options.get_by_role("button", name="계정: me@example.com")).to_be_visible()
    options.get_by_role("radio", name="Opus", exact=True).click()
    options.get_by_role("button", name="열기", exact=True).click()
    expect(account).to_contain_text("me@example.com")

    # It is in use, and then it is not.
    agents()
    accounts().get_by_role("button", name="회사 메뉴").click()
    menu("삭제")
    page.locator(".dialog button[type=submit]").click()
    notice("이 계정을 쓰는 세션을 먼저 종료하세요")
    page.keyboard.press("Escape")
    talks = page.locator(".group.main .tab").filter(has_text="Fix the login redirect")
    expect(talks).to_have_count(2)
    # One tab is closed, the other only ends.
    page.locator(".group.main .tab.front .tab-close").click()
    page.locator(".dialog button[type=submit]").click()
    expect(talks).to_have_count(1)
    talks.locator(".tab-main").click()
    expect(account).to_contain_text("회사")
    page.locator(".group.main .xterm-helper-textarea").focus()
    page.keyboard.press("Enter")
    say("/exit")
    button("이어서 실행").wait_for()
    agents()
    accounts().get_by_role("button", name="회사 메뉴").click()
    menu("삭제")
    page.locator(".dialog button[type=submit]").click()
    expect(accounts()).not_to_contain_text("회사")
    page.keyboard.press("Escape")
    # The tab whose account is gone goes on with another one.
    expect(account).to_contain_text("삭제된 계정")
    account.click()
    page.get_by_role("menuitemradio", name="me@example.com").click()
    expect(account).to_have_count(0)
    expect(button("이어서 실행")).to_have_count(0)
    page.wait_for_timeout(1500)
    shot("after-removal")
    talks.locator(".tab-close").click()
    page.locator(".dialog button[type=submit]").click()
    expect(talks).to_have_count(0)
    (fixtures / "claude-talks").unlink()
    assert not (root / ".claude/fixture-login").exists()
    assert (root / ".claude/projects/fixture").is_dir(), "the conversation went with the account"
    print("Signing in, accounts of projects, limits and going on with another account passed")

    # A task with tabs shows its empty line again when it is asked for something new.
    click("새 탭")
    menu("새 요청")
    expect(request).to_be_focused()
    chip("에이전트").click()
    agent_list("Codex CLI").get_by_role("radio", name="high", exact=True).click()
    page.keyboard.press("Escape")
    expect(chip("에이전트")).to_contain_text("high")
    request.fill("내보내기 요청 & %PATH%")
    request.press("Enter")
    wait_for_file("continued")
    assert json.loads((fixtures / "continued").read_text(encoding="utf-8")) == [
        "-c", "model_reasoning_effort=high"]
    # The one question there is leads to its task, where it is answered.
    question = page.locator(".questions:not(.progress)")
    reply = page.get_by_label("답변", exact=True)
    expect(question).to_contain_text("답변할 질문")
    page.locator(".project", has=button("새 프로젝트 새 작업")).locator(".task").first.click()
    expect(reply).to_have_count(0)
    question.click()
    expect(page.locator(".asked h2 > span")).to_have_text("파일 형식을 선택해 주세요.")
    expect(reply).to_be_focused()
    reply.fill("CSV & %PATH%")
    reply.press("Enter")
    wait_for_file("resumed")
    expect(question).to_have_count(0)
    expect(reply).to_have_count(0)
    assert page.evaluate("performance.getEntriesByName('worky.task.start').length") == 1
    persisted = page.evaluate("JSON.stringify(localStorage)")
    assert "내보내기 요청" not in persisted and "CSV & %PATH%" not in persisted
    print("Direct request, preserved effort, asynchronous question and same-session answer passed")
    page.keyboard.press("Escape")

    # This new branch is clean. Do not edit or commit the unsaved test files
    # in the original checkout to make a parallel run possible.
    page.keyboard.press("Control+Shift+n")
    chip("에이전트").click()
    agent_list("Codex CLI")
    page.keyboard.press("Escape")
    page.get_by_role("combobox", name="브랜치").fill("feat/parallel")
    submit()
    request.fill("병렬로 처리해줘\n- README.md: 소개 수정 및 언어 선택\n- guide.md: 가이드 작성")
    expect(page.locator(".say-foot")).to_contain_text("별도 브랜치")
    request.press("Enter")
    going = page.locator(".questions.progress")
    progress = page.locator(".popover .run")
    going.click()
    def wait_for_steps(count):
        page.wait_for_function("""count => document.querySelectorAll('.work-step .passed').length === count
            || document.querySelector('.work-step .failed, .work-step .conflict, .work-step .unknown') !== null""",
            arg=count, timeout=300000)
        assert progress.locator(".passed").count() == count, progress.text_content()

    # One worker waits for a user decision. Its sibling and a new independent
    # request can both finish before we answer. No worker is relaunched.
    wait_for_steps(1)
    expect(progress.locator(".waiting_input")).to_have_count(1, timeout=90000)
    page.reload()
    going.click()
    updates = progress.locator(".worker-updates")
    updates.locator("summary").click()
    expect(updates).to_contain_text("guide.md → README.md")
    expect(updates).to_contain_text("GET /v2/example")
    progress.locator("header button").click()
    menu("작업 추가…")
    line.fill("faq.md")
    expect(page.locator(".dialog [role=alert]")).to_contain_text("확인하세요")
    line.fill("faq.md: 예제 추가")
    enter("추가faq.md")
    page.locator(".dialog").wait_for(state="hidden")
    going.click()
    expect(progress.locator(".work-step")).to_have_count(4)
    wait_for_steps(2)
    expect(progress.locator(".waiting_input")).to_have_count(1)
    # The question of a worker leads to the worker, which stands under its task and whose menu has the run as well.
    page.keyboard.press("Escape")
    question.click()
    expect(page.locator(".asked h2 > span")).to_have_text("문서에 쓸 언어를 골라 주세요.")
    page.locator(".kid[aria-current]").click(button="right")
    expect(page.get_by_role("menuitem", name="병렬 작업 중단")).to_be_visible()
    page.keyboard.press("Escape")
    # What it stands under is not put away while it waits.
    page.locator(".kid[aria-current]").locator("xpath=preceding::button[contains(concat(' ', @class, ' '), ' task ')][1]").click(button="right")
    expect(page.get_by_role("menuitem", name="보관", exact=True)).to_be_disabled()
    page.keyboard.press("Escape")
    shot("question")
    reply.fill("한국어")
    reply.press("Enter")
    expect(question).to_have_count(0)
    going.click()
    wait_for_steps(4)
    updates.locator("summary").click()
    expect(updates).to_contain_text("반영 보고")
    assert progress.locator(".work-step", has_text="통합 브랜치").count() == 1
    result = progress.locator(".work-step", has_text="통합 브랜치").locator("code").last.inner_text()
    for path, marker in (("README.md", "edit-1"), ("guide.md", "edit-2"), ("faq.md", "edit-3")):
        assert git(checkout, "show", result + ":" + path).count(marker) == 1
    readme = git(checkout, "show", result + ":README.md")
    assert "한국어" in readme and readme.count("GET /v2/example") == 1
    assert "GET /v2/example" not in git(checkout, "show", result + ":faq.md")
    assert not list(Path(str(checkout) + ".worktrees").glob("verify-*"))
    assert git(checkout, "rev-parse", "feat/parallel") == git(checkout, "rev-parse", "HEAD")
    assert (checkout / "one.ts").read_bytes() == external
    shot("runs")
    progress.locator("header button").click()
    menu("작업 폴더 예약 해제")
    expect(page.locator(".questions")).to_have_count(0)
    print("Targeted worker update, reconnect, user decision, extra task, verification and integration passed")


# Records a changing canvas, as the text of a WebM file. A recorder that has
# just started can take a while until it has its first picture.
CLIP = """async () => {
  const canvas = Object.assign(document.createElement("canvas"), { width: 64, height: 48 });
  const paint = canvas.getContext("2d");
  const recorder = new MediaRecorder(canvas.captureStream(20), { mimeType: "video/webm" });
  const parts = [];
  recorder.ondataavailable = (event) => parts.push(event.data);
  const stopped = new Promise((resolve) => { recorder.onstop = resolve; });
  recorder.start(100);
  const size = () => parts.reduce((sum, part) => sum + part.size, 0);
  for (let i = 0; i < 200 && size() < 1500; i++) {
    paint.fillStyle = `hsl(${i * 30} 70% 60%)`;
    paint.fillRect(0, 0, 64, 48);
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  recorder.stop();
  await stopped;
  const bytes = new Uint8Array(await new Blob(parts).arrayBuffer());
  return btoa(String.fromCharCode(...bytes));
}"""


def samples(folder):
    """One small file for each kind of preview."""
    rows = b"".join(b"\0" + b"\x40\x80\xc0" * 8 for _ in range(8))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    (folder / "dot.png").write_bytes(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 8, 8, 8, 2, 0, 0, 0))
                                     + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b""))
    (folder / "shape.svg").write_text('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><path d="M0 0h9v9z"/></svg>', encoding="utf-8")
    (folder / "note.md").write_text("# Note\n\nfirst $E[X]>0$ line\nsecond\n\n* [ ] box\n\nLast.\n", encoding="utf-8", newline="\n")
    (folder / "cells.csv").write_text("이름,값\n" + '"a, b",1\n' * 3000, encoding="utf-8")
    (folder / "data.json").write_text('{"kind": "workspace", "items": [1, 2]}', encoding="utf-8")
    (folder / "page.css").write_text("h1 { color: rgb(1, 2, 3) }", encoding="utf-8")
    (folder / "page.html").write_text('<link rel="stylesheet" href="page.css"><h1>Page</h1><script>top.ran = true</script>', encoding="utf-8")
    (folder / "study.ipynb").write_text(json.dumps({"cells": [
        {"cell_type": "markdown", "source": "[link](https://worky.invalid/)"},
        {"cell_type": "code", "source": "1 + 1", "execution_count": 1, "outputs": []}]}), encoding="utf-8")
    (folder / "paper.pdf").write_bytes(b"%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n"
                                       b"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n"
                                       b"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 72 72]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF")
    with wave.open(str(folder / "tone.wav"), "wb") as sound:
        sound.setnchannels(1)
        sound.setsampwidth(2)
        sound.setframerate(8000)
        sound.writeframes(b"\0\0" * 800)
    shutil.copy(DESKTOP / "src/fonts/worky-mono.woff2", folder / "face.woff2")


def check_waking(browser, binary, origin, root, env):
    """An agent that was put to sleep goes on when its tab is opened."""
    talk = "0a1b2c3d-0000-4000-8000-0000000051ee"
    (root / "agent-fixtures" / "claude-talks").touch()
    folder = root / ".claude" / "projects" / "fixture"
    folder.mkdir(parents=True, exist_ok=True)
    (folder / (talk + ".jsonl")).write_text("what we said before\n", encoding="utf-8")
    work = root / "asleep"
    subprocess.run(["git", "init", "-q", "-b", "main", str(work)], env=env, check=True)
    subprocess.run(["git", "-C", str(work), "commit", "-q", "--allow-empty", "-m", "Start"], env=env, check=True)
    config = root / "asleep-daemon"
    config.mkdir()
    then = "2026-01-01T00:00:00Z"
    (config / "projects.json").write_text(json.dumps({"projects": [
        {"id": "p_asleep", "name": "asleep", "path": str(work)}]}), encoding="utf-8")
    (config / "sessions.json").write_text(json.dumps({"sessions": [{
        "id": "s_asleep", "name": "claude", "cwd": str(work), "command": ["claude"], "cols": 80, "rows": 24,
        "createdAt": then, "activityAt": then, "title": "Sleep on it", "offset": 0, "statusLine": True,
        "conversation": talk, "asleep": True}]}), encoding="utf-8")
    with daemon(binary, origin, config, env) as (addr, token):
        page = browser.new_context(locale="ko-KR").new_page()
        page.set_default_timeout(45000)
        errors = []
        page.on("pageerror", lambda exc: errors.append(exc.stack or exc))
        heard = listen(page)
        page.goto(origin + "/?" + urlencode({"daemon": f"ws://{addr}/v1/ws", "token": token}))
        row = page.locator(".side").get_by_text("Sleep on it").first
        row.wait_for(timeout=15000)
        page.wait_for_timeout(1000)
        assert b"ready" not in heard, "it woke with nobody looking at it"
        row.click()
        # Its tab is the only one. The name changes once it is awake.
        expect(page.locator(".group.main .tab.front")).to_have_count(1)
        for _ in range(100):
            if b"what we said before" in heard:
                break
            expect(page.get_by_text("세션 종료됨")).to_have_count(0)
            page.wait_for_timeout(100)
        assert b"what we said before" in heard, "it does not wake"
        expect(page.get_by_role("button", name="이어서 실행")).to_have_count(0)
        if shots := os.environ.get("WORKY_SHOTS"):
            page.wait_for_timeout(2500)
            page.screenshot(path=str(Path(shots) / "awake.png"))
        assert not errors, errors
    print("An agent that slept went on when its tab was opened")


def main():
    if not (DESKTOP / "dist" / "index.html").is_file():
        raise SystemExit("Build the frontend first.")
    with tempfile.TemporaryDirectory(prefix="worky-smoke-") as tmp:
        root = Path(tmp).resolve()
        binary = os.environ.get("WORKY_TEST_DAEMON")
        if binary:
            binary = Path(binary).resolve(strict=True)
        else:
            binary = root / ("workyd.exe" if os.name == "nt" else "workyd")
            subprocess.run(["go", "build", "-o", binary, "./cmd/workyd"],
                           cwd=REPO / "daemon", check=True)
        # Never read or update developer Git settings, credentials or projects.
        git_config = root / ".gitconfig"
        git_config.write_text("[user]\n name = Worky Test\n email = test@example.invalid\n"
                              "[core]\n autocrlf = false\n", encoding="utf-8")
        # The same goes for their agents, whose directories these variables name.
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "CLAUDE", "ANTHROPIC", "CODEX", "OPENAI"))}
        env.update(HOME=str(root), USERPROFILE=str(root), GIT_CONFIG_NOSYSTEM="1",
                   GIT_CONFIG_GLOBAL=str(git_config))
        browser_exe = os.environ.get("WORKY_BROWSER") or (
            shutil.which("google-chrome") or shutil.which("chromium")
        )
        agent_fixtures.install(root, env, binary)
        (root / ".codex").mkdir(exist_ok=True)
        (root / ".codex/config.toml").write_text('model = "gpt-7"\nmodel_reasoning_effort = "low"\n', encoding="utf-8")
        with frontend() as origin, daemon(binary, origin, root / "local", env) as local, sync_playwright() as pw:
            browser = pw.chromium.launch(executable_path=browser_exe)
            try:
                page = browser.new_page(locale="ko-KR")
                page.set_default_timeout(45000)
                expect.set_options(timeout=30000)
                errors = []
                page.on("pageerror", lambda exc: errors.append(exc.stack or exc))
                heard = listen(page)
                page.context.grant_permissions(["clipboard-read", "clipboard-write"], origin=origin)
                query = urlencode({"daemon": f"ws://{local[0]}/v1/ws", "token": local[1]})
                page.goto(origin + "/?" + query)
                try:
                    check(page, root, env, heard)
                except Exception:
                    if folder := os.environ.get("WORKY_SHOTS"):
                        page.screenshot(path=str(Path(folder) / "failure.png"))
                    print("Page errors:", errors)
                    raise
                assert not errors, errors
            finally:
                browser.close()
        with frontend() as origin, sync_playwright() as pw:
            browser = pw.chromium.launch(executable_path=browser_exe)
            try:
                check_waking(browser, binary, origin, root, env)
            finally:
                browser.close()


if __name__ == "__main__":
    main()
