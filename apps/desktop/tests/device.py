"""Connect two real daemons with a link, and work in a terminal over it.

One is the computer that lets the other in. Each has a window of its own. Needs
what smoke.py needs, and takes the same variables.
"""
import base64
import json
import os
import re
import socket
import subprocess
import tempfile
import time
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

import agent_fixtures
from smoke import REPO, frontend
from team import Daemon, add_project, repository, shot

# What an earlier version kept of a device. The token was in there at first.
OLD = [{"id": "h_0123456789", "label": "옛 서버", "url": "ws://192.0.2.10:7433/v1/ws", "token": "an-old-token", "local": False},
       {"id": "h_9876543210", "label": "안 쓰는 서버", "url": "ws://192.0.2.11:7433/v1/ws", "token": "", "remember": True, "local": False}]


def content(link):
    raw = link.removeprefix("worky://device/")
    return json.loads(base64.urlsafe_b64decode(raw + "=" * (-len(raw) % 4)))


def renamed(link, name):
    """The same link from a computer of another name."""
    data = json.dumps({**content(link), "n": name}, ensure_ascii=False, separators=(",", ":")).encode()
    return "worky://device/" + base64.urlsafe_b64encode(data).decode().rstrip("=")


def section(page, title):
    return page.locator(".setting").filter(has=page.get_by_role("heading", name=title, exact=True))


def known(page):
    return section(page, "등록된 기기").locator(".setting-row")


def allowed(page):
    return section(page, "이 컴퓨터에 들어올 수 있는 기기").locator(".setting-row")


def open_devices(page):
    page.locator(".side-list, .home").first.wait_for()
    page.keyboard.press("Control+,")
    page.locator(".side nav .row", has_text="기기").click()
    known(page).first.wait_for()


def make_link(page):
    page.get_by_role("button", name="링크 만들기", exact=True).click()
    field = page.locator(".dialog input[readonly]")
    expect(field).to_have_value(re.compile("^worky://device/"))
    link = field.input_value()
    assert len(link) <= 300, len(link)
    return link


def paste(page, link):
    field = page.locator(".dialog").get_by_role("combobox", name="링크")
    field.fill(link)
    return field


def rename(page, row, name):
    row.get_by_role("button", name=re.compile("메뉴$")).click()
    page.get_by_role("menuitem", name="이름 바꾸기").click()
    field = page.get_by_label("이름", exact=True)
    field.fill(name)
    field.press("Enter")
    expect(field).to_have_count(0)


def check_qr(page, modules):
    """What is drawn, pixel by pixel, against the modules the daemon sent."""
    code = page.locator(".dialog .qr")
    picture = base64.b64encode(code.screenshot()).decode()
    seen = page.evaluate("""async ([picture, count]) => {
      const image = new Image();
      image.src = "data:image/png;base64," + picture;
      await image.decode();
      const canvas = new OffscreenCanvas(image.width, image.height), paint = canvas.getContext("2d");
      paint.drawImage(image, 0, 0);
      const step = image.width / (count + 8), rows = [];
      for (let y = 0; y < count + 8; y++) {
        let row = "";
        for (let x = 0; x < count + 8; x++) {
          const [r, g, b] = paint.getImageData(Math.floor((x + .5) * step), Math.floor((y + .5) * step), 1, 1).data;
          row += r + g + b < 60 ? "1" : r + g + b > 700 ? "0" : "?";
        }
        rows.push(row);
      }
      return rows;
    }""", [picture, len(modules)])
    light = "0" * (len(modules) + 8)
    # The corners of the frame are round, outside the margin that counts.
    inner = [row[1:-1] for row in seen[1:-1]]
    want = [light] * 4 + ["0000" + row + "0000" for row in modules] + [light] * 4
    assert inner == [row[1:-1] for row in want[1:-1]], "the code on the screen is not the one that was sent"


def relays(page):
    return section(page, "릴레이").locator(".setting-row")


def check_relays(page, daemon):
    """The relays of a computer. There is none that answers, so a file says that there was one."""
    expect(relays(page)).to_have_text(["없음"])
    page.get_by_role("button", name="릴레이 추가").click()
    field = page.locator(".dialog").get_by_role("combobox", name="릴레이 주소")
    field.fill("127.0.0.1")
    expect(page.locator(".dialog [role=alert]")).to_have_text("릴레이 주소가 아닙니다")
    field.fill("https://Relay.invalid/")
    expect(page.locator(".dialog [role=option]")).to_have_text("relay.invalid 추가")
    shot(page, "device-relay-add")
    page.keyboard.press("Enter")
    expect(page.locator(".dialog [role=alert]")).to_have_text("릴레이가 응답하지 않습니다")
    page.keyboard.press("Escape")
    page.locator(".dialog").wait_for(state="hidden")
    expect(relays(page)).to_have_text(["없음"])

    daemon.kill()
    (daemon.config / "relays.json").write_text(json.dumps({"relays": ["relay.invalid", "relay-2.invalid"]}), encoding="utf-8")
    daemon.start()
    # Nobody may come in, so it waits at neither.
    expect(relays(page)).to_have_text(["relay.invalid", "relay-2.invalid"])
    make_link(page)
    expect(relays(page)).to_have_text(["relay.invalid연결 중…", "relay-2.invalid연결 중…"])
    page.keyboard.press("Escape")
    page.locator(".dialog").wait_for(state="hidden")
    expect(relays(page)).to_have_text(["relay.invalid", "relay-2.invalid"])
    relays(page).first.get_by_role("button", name="relay.invalid 삭제").click()
    expect(page.locator(".dialog h1")).to_have_text("relay.invalid 릴레이를 삭제할까요?")
    page.locator(".dialog button[type=submit]").click()
    expect(relays(page)).to_have_text(["relay-2.invalid"])
    shot(page, "device-relays")
    relays(page).first.get_by_role("button", name="relay-2.invalid 삭제").click()
    page.locator(".dialog button[type=submit]").click()
    expect(relays(page)).to_have_text(["없음"])
    assert json.loads((daemon.config / "relays.json").read_text(encoding="utf-8")) == {"relays": []}
    print("Relays are added, kept and removed")


def lock_out(page, name):
    allowed(page).first.get_by_role("button", name=name + " 메뉴").click()
    page.get_by_role("menuitem", name="접속 막기").click()
    expect(page.locator(".dialog h1")).to_have_text(name + " 기기의 접속을 막을까요?")
    page.locator(".dialog button[type=submit]").click()
    page.locator(".dialog").wait_for(state="hidden")


def type_command(page, text):
    page.locator(".group.main .xterm-helper-textarea").focus()
    page.keyboard.type(text)
    page.keyboard.press("Enter")


def check(studio, laptop, there, here, root, codes):
    # A device of an earlier version is still there, without its token.
    open_devices(laptop)
    expect(known(laptop)).to_have_count(3)
    expect(known(laptop).nth(1)).to_contain_text("옛 서버")
    expect(known(laptop).nth(1)).to_contain_text("연결되지 않음")
    assert "an-old-token" not in laptop.evaluate("JSON.stringify(localStorage)")
    shot(laptop, "device-old")
    check_relays(laptop, here)

    # What is pasted is looked at before anything is asked.
    laptop.get_by_role("button", name="기기 추가").click()
    field = paste(laptop, "100.64.0.2:7433")
    expect(laptop.locator(".dialog [role=alert]")).to_have_text("기기 링크가 아닙니다")
    field.fill("worky://team/abc")
    expect(laptop.locator(".dialog [role=alert]")).to_have_text("팀 초대 링크입니다")

    open_devices(studio)
    expect(allowed(studio)).to_have_text(["없음"])
    expect(studio.get_by_role("switch")).to_have_count(0)
    shot(studio, "device-nobody")
    link = make_link(studio)
    expect(studio.locator(".device-wait")).to_contain_text("기기를 기다리는 중")
    expect(studio.locator(".device-wait .num")).to_have_text(re.compile("^(10:00|9:5.)$"))
    check_qr(studio, codes[-1])
    shot(studio, "device-link")
    studio.get_by_role("button", name="링크 복사").click()
    assert studio.evaluate("navigator.clipboard.readText()") == link
    size = studio.locator(".dialog").bounding_box()

    paste(laptop, renamed(link, "작업실"))
    expect(laptop.locator(".dialog [role=option]")).to_have_text("작업실에 연결")
    shot(laptop, "device-add")
    laptop.keyboard.press("Enter")
    laptop.locator(".dialog").wait_for(state="hidden")
    expect(laptop.locator(".notice")).to_contain_text("작업실 기기를 연결했습니다")
    # The other window knows it without being asked, and has nothing left to do.
    studio.locator(".dialog").wait_for(state="hidden")
    expect(studio.locator(".notice")).to_contain_text("기기를 연결했습니다")
    expect(known(laptop)).to_have_count(4)
    expect(known(laptop).last).to_contain_text("연결됨")
    rename(laptop, known(laptop).last, "작업실")
    expect(known(laptop).last).to_contain_text("작업실")
    expect(allowed(studio)).to_have_count(1)
    expect(allowed(studio).first).to_contain_text("연결됨")
    rename(studio, allowed(studio).first, "노트북")
    expect(allowed(studio).first).to_contain_text("노트북")
    print("A link connects a device, and both windows say so")

    # The laptop works in a terminal of the other one.
    studio.keyboard.press("Escape")
    add_project(studio, root / "studio app")
    laptop.keyboard.press("Escape")
    task = laptop.locator(".task", has_text="작업실").first
    task.click()
    expect(laptop.get_by_label("작업 요청", exact=True)).to_be_visible()
    laptop.get_by_role("button", name="새 탭", exact=True).click()
    laptop.get_by_role("menuitem", name=re.compile("^터미널")).click()
    laptop.locator(".group.main .xterm-screen").first.wait_for()
    laptop.wait_for_timeout(1500)
    type_command(laptop, "git tag over-the-link")
    tag = root / "studio app" / ".git" / "refs" / "tags" / "over-the-link"
    deadline = time.monotonic() + 30
    while not tag.exists() and time.monotonic() < deadline:
        laptop.wait_for_timeout(100)
    assert tag.exists(), "what was typed did not get there"
    # The session is one of the other computer's own.
    studio.locator(".task").first.click()
    studio.locator(".group.main .xterm-screen").first.wait_for()
    shot(laptop, "device-terminal")
    print("A terminal on the other computer works over the link")

    # A project of the other computer is found from here: its folders are gone
    # through in the same line, and a name is looked for over there.
    studio.get_by_role("button", name="추가", exact=True).click()
    studio.get_by_role("menuitem", name="프로젝트 추가").click()
    studio.locator(".dialog").get_by_role("combobox").fill("~/projects/api")
    studio.locator(".dialog [role=option]", has_text="api-server").click()
    studio.locator(".dialog").wait_for(state="hidden")
    laptop.get_by_role("button", name="추가", exact=True).click()
    laptop.get_by_role("menuitem", name="프로젝트 추가").click()
    line = laptop.locator(".dialog").get_by_role("combobox")
    rows = laptop.locator(".dialog [role=option]")
    expect(laptop.locator(".dialog .chip")).to_contain_text("작업실")
    laptop.locator(".dialog .chip").click()
    laptop.get_by_role("menuitemradio", name=re.compile("이 컴퓨터")).click()
    expect(laptop.locator(".dialog .chip")).to_contain_text("이 컴퓨터")
    laptop.locator(".dialog .chip").click()
    laptop.get_by_role("menuitemradio", name=re.compile("작업실")).click()
    rows.filter(has_text="폴더 찾아보기").click()
    expect(line).to_have_value("~/")
    line.fill("~/projects/")
    expect(rows.first).to_contain_text("mobile-app")
    expect(rows.first).to_contain_text("develop")
    expect(rows.nth(1)).to_contain_text("api-server추가됨")
    shot(laptop, "win-far")
    rows.filter(has_text="design-notes").click()
    expect(line).to_have_value("~/projects/design-notes/")
    line.fill("mobile")
    expect(rows).to_have_count(1)
    laptop.keyboard.press("Enter")
    laptop.locator(".dialog").wait_for(state="hidden")
    expect(laptop.locator(".project-fold", has_text="mobile-app")).to_be_visible()
    # One project on both. Only what is on the other computer is put away.
    laptop.keyboard.press("Control+o")
    laptop.locator(".dialog .chip").click()
    laptop.get_by_role("menuitemradio", name=re.compile("이 컴퓨터")).click()
    line.fill(str(root / "studio app"))
    expect(laptop.locator(".dialog [role=option][aria-selected=true]")).to_contain_text("studio app")
    line.press("Enter")
    laptop.locator(".dialog").wait_for(state="hidden")
    both = laptop.locator(".project", has=laptop.locator(".project-fold", has_text="studio app"))
    mine = both.locator(".task:not(.others)")
    expect(mine).to_have_count(2)
    far = lambda name: laptop.locator(".menu").get_by_role("menuitem", name=re.compile(f"^{name}.*작업실"))
    both.locator(".project-head").click(button="right")
    far("보관").click()
    expect(mine).to_have_count(1)
    expect(mine).not_to_contain_text("작업실")
    expect(both.locator(".others")).to_have_text("보관한 작업 1개")
    shot(laptop, "device-archived")
    both.locator(".project-head").click(button="right")
    far("보관 해제").click()
    expect(mine).to_have_count(2)
    both.locator(".project-head").click(button="right")
    laptop.locator(".menu").get_by_role("menuitem", name=re.compile("^목록에서 빼기.*이 컴퓨터")).click()
    laptop.locator(".dialog .btn").last.click()
    expect(mine).to_have_count(1)
    task.click()
    print("A project is found on the other computer")

    # The other one goes down without a word, and comes back.
    there.kill()
    expect(laptop.locator(".strip.warn").first).to_contain_text("작업실")
    there.start()
    expect(laptop.locator(".strip.warn")).to_have_count(0)
    open_devices(laptop)
    expect(known(laptop).last).to_contain_text("연결됨")
    shot(laptop, "device-list")
    print("It is found again after a restart")

    # Out means out, right away.
    open_devices(studio)
    expect(allowed(studio).first).to_contain_text("연결됨")
    shot(studio, "device-guests")
    lock_out(studio, "노트북")
    expect(known(laptop).last).to_contain_text("기기에서 이 컴퓨터를 삭제했습니다")
    expect(allowed(studio)).to_have_text(["없음"])
    shot(laptop, "device-removed")
    laptop.wait_for_timeout(3000)
    expect(known(laptop).last.get_by_role("button", name="링크로 연결")).to_be_visible()

    # A new link lets it in again, under the name it had.
    link = make_link(studio)
    known(laptop).last.get_by_role("button", name="링크로 연결").click()
    paste(laptop, link)
    laptop.keyboard.press("Enter")
    laptop.locator(".dialog").wait_for(state="hidden")
    expect(known(laptop).last).to_contain_text("연결됨")
    expect(known(laptop).last).to_contain_text("작업실")
    expect(allowed(studio)).to_have_count(1)
    lock_out(studio, socket.gethostname())
    known(laptop).last.get_by_role("button", name="링크로 연결").click()
    paste(laptop, renamed(link, "작업실"))
    laptop.keyboard.press("Enter")
    expect(laptop.locator(".dialog [role=alert]")).to_have_text("이미 쓴 링크입니다")
    expect(laptop.locator(".notice")).to_have_count(0)
    shot(laptop, "device-used")
    # Closing the window ends a link that was not copied. One that was stays.
    first = make_link(studio)
    studio.keyboard.press("Escape")
    studio.locator(".dialog").wait_for(state="hidden")
    second = make_link(studio)
    studio.locator(".dialog input[readonly]").focus()
    studio.keyboard.press("Control+c")
    assert studio.evaluate("navigator.clipboard.readText()") == second
    studio.keyboard.press("Escape")
    studio.locator(".dialog").wait_for(state="hidden")
    paste(laptop, first)
    laptop.keyboard.press("Enter")
    expect(laptop.locator(".dialog [role=alert]")).to_have_text("만료된 링크입니다")
    paste(laptop, second)
    laptop.keyboard.press("Enter")
    laptop.locator(".dialog").wait_for(state="hidden")
    expect(known(laptop).last).to_contain_text("연결됨")
    print("A device that was locked out needs a new link")

    # One from an earlier version keeps its name, and is there once.
    known(laptop).last.get_by_role("button", name="작업실 메뉴").click()
    laptop.get_by_role("menuitem", name="삭제").click()
    laptop.locator(".dialog button[type=submit]").click()
    expect(known(laptop)).to_have_count(3)
    known(laptop).nth(1).get_by_role("button", name="링크로 연결").click()
    paste(laptop, make_link(studio))
    laptop.keyboard.press("Enter")
    laptop.locator(".dialog").wait_for(state="hidden")
    expect(known(laptop)).to_have_count(3)
    row = known(laptop).filter(has_text="옛 서버")
    expect(row).to_contain_text("연결됨")
    laptop.reload()
    open_devices(laptop)
    expect(known(laptop)).to_have_count(3)
    expect(row).to_contain_text("연결됨")
    known(laptop).filter(has_text="안 쓰는 서버").get_by_role("button", name="안 쓰는 서버 메뉴").click()
    laptop.get_by_role("menuitem", name="삭제").click()
    laptop.locator(".dialog button[type=submit]").click()
    expect(known(laptop)).to_have_count(2)
    print("Devices of an earlier version go on with a link")

    # Nothing answers there. The row says so, after the time that takes.
    laptop.get_by_role("button", name="기기 추가").click()
    link = make_link(studio)
    there.kill()
    paste(laptop, link)
    laptop.keyboard.press("Enter")
    expect(laptop.locator(".dialog [role=alert]")).to_have_text("기기가 응답하지 않습니다")
    laptop.keyboard.press("Escape")
    there.start()
    expect(studio.locator(".dialog")).to_contain_text("링크가 만료되었습니다")
    assert studio.locator(".dialog").bounding_box() == size
    shot(studio, "device-over")
    studio.get_by_role("button", name="새 링크 만들기").click()
    expect(studio.locator(".device-wait")).to_contain_text("기기를 기다리는 중")
    assert studio.locator(".dialog input[readonly]").input_value() != link
    studio.keyboard.press("Escape")
    print("Links that ended and computers that are gone are told apart")

    # The code stays black on white in a light theme, and English fits.
    studio.evaluate("document.documentElement.dataset.theme = 'paper'")
    studio.locator(".dialog").wait_for(state="hidden")
    make_link(studio)
    check_qr(studio, codes[-1])
    shot(studio, "device-link-paper")
    studio.keyboard.press("Escape")
    studio.evaluate("document.documentElement.dataset.theme = 'ink'")
    studio.locator(".side nav .row").first.click()
    studio.get_by_role("button", name="English").click()
    studio.locator(".side nav .row", has_text="Devices").click()
    studio.get_by_role("button", name="Create link").click()
    expect(studio.locator(".device-wait")).to_contain_text("Waiting for the device")
    shot(studio, "device-link-en")

    # The time is over: the window offers another one in its place.
    studio.clock.fast_forward("10:01")
    expect(studio.locator(".dialog")).to_contain_text("The link has expired")
    studio.keyboard.press("Escape")

    for page, daemon in (studio, there), (laptop, here):
        kept = page.evaluate("JSON.stringify(localStorage)")
        token = (daemon.config / "token").read_text().strip()
        for secret in (token, content(link)["s"], content(second)["s"]):
            assert secret not in kept, "a secret is in the window's storage"


def main():
    with tempfile.TemporaryDirectory(prefix="worky-device-", ignore_cleanup_errors=True) as tmp:
        root = Path(tmp).resolve()
        binary = os.environ.get("WORKY_TEST_DAEMON")
        if not binary:
            binary = root / ("workyd.exe" if os.name == "nt" else "workyd")
            subprocess.run(["go", "build", "-o", binary, "./cmd/workyd"], cwd=REPO / "daemon", check=True)
        config = root / ".gitconfig"
        config.write_text("[user]\n name = Test\n email = test@example.invalid\n", encoding="utf-8")
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "CLAUDE", "ANTHROPIC", "CODEX", "OPENAI"))}
        env.update(HOME=str(root), USERPROFILE=str(root), GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=str(config))
        agent_fixtures.install(root, env, Path(binary))
        repository(root / "studio app", env, "Studio")
        for name in ("archive", "design-notes"):
            (root / "projects" / name).mkdir(parents=True)
        repository(root / "projects/api-server", env, "API")
        repository(root / "projects/mobile-app", env, "Mobile")
        subprocess.run(["git", "-C", root / "projects/mobile-app", "branch", "-M", "develop"], env=env, check=True)
        with frontend() as origin, sync_playwright() as pw:
            browser = pw.chromium.launch(executable_path=os.environ.get("WORKY_BROWSER"))
            daemons, errors, pages, codes = [], [], [], []
            expect.set_options(timeout=30000)

            def heard(message):
                if isinstance(message, str) and '"qr":' in message:
                    codes.append(json.loads(message)["result"]["qr"])

            try:
                for name in ("studio", "laptop"):
                    d = Daemon(binary, origin, root / name, env)
                    daemons.append(d)
                    context = browser.new_context(locale="ko-KR", viewport={"width": 1180, "height": 760})
                    context.grant_permissions(["clipboard-read", "clipboard-write"], origin=origin)
                    page = context.new_page()
                    page.set_default_timeout(30000)
                    page.on("pageerror", lambda e: errors.append(e.stack))
                    if name == "studio":
                        page.clock.install()
                        page.on("websocket", lambda ws: ws.on("framereceived", heard))
                    else:
                        # Only the first time, as an update finds it.
                        context.add_init_script("localStorage.getItem('worky.hosts') ?? localStorage.setItem('worky.hosts', " + json.dumps(json.dumps(OLD)) + ")")
                    page.goto(d.url(origin))
                    pages.append(page)
                check(*pages, *daemons, root, codes)
                assert not errors, errors
                print("device: ok")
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
