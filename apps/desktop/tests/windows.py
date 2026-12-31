"""Go through the windows with the keyboard alone, in Korean and in English.

Each is looked at in all themes, and in English in a narrow window as well: none
may be cut off or leave its frame, everything that can be pressed has a name,
and closing one puts the focus back where it was. Needs what smoke.py needs, and
takes the same variables.
"""
import json
import os
import re
import socket
import subprocess
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

import agent_fixtures
from smoke import REPO, frontend
from team import Daemon

THEMES = ("charcoal", "black", "paper", "ink")
# What is wrong with the window or the list in front, if anything is.
LOOK = """(what) => {
  const box = [...document.querySelectorAll(what ?? ".popover, .dialog")].at(-1), wrong = [];
  if (!box) return ["nothing is open"];
  const at = box.getBoundingClientRect();
  if (at.left < 0 || at.top < 0 || at.right > innerWidth + .5 || at.bottom > innerHeight + .5) wrong.push("outside of the window: " + JSON.stringify(at));
  if (box.scrollWidth > box.clientWidth + 1) wrong.push("wider than its frame");
  if (box.scrollHeight > box.clientHeight + 1 && at.height < innerHeight - 60) wrong.push("cut off although there is room");
  for (const el of box.querySelectorAll("button, input, textarea, [role=option], [role=switch], [role=radio]")) {
    const r = el.getBoundingClientRect();
    if (!r.width) continue;
    if (r.left < at.left - 1 || r.right > at.right + 1) wrong.push("leaves the frame: " + el.outerHTML.slice(0, 120));
    const name = el.getAttribute("aria-label") || el.closest("label")?.textContent || el.textContent || el.title;
    if (!name.trim()) wrong.push("has no name: " + el.outerHTML.slice(0, 120));
  }
  if (box.matches(".dialog") && !box.getAttribute("aria-label")) wrong.push("the window has no name");
  // Text has to stand out from what is behind it.
  const rgb = (c) => { const p = Object.assign(new OffscreenCanvas(1, 1)).getContext("2d"); p.fillStyle = c; p.fillRect(0, 0, 1, 1); return [...p.getImageData(0, 0, 1, 1).data].slice(0, 3); };
  const light = ([r, g, b]) => { const f = (v) => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; return .2126 * f(r) + .7152 * f(g) + .0722 * f(b); };
  const back = light(rgb(getComputedStyle(box).backgroundColor));
  for (const el of box.querySelectorAll("*")) {
    if (![...el.childNodes].some((n) => n.nodeType === 3 && n.data.trim()) || el.closest(":disabled, .btn, .cli-tick, title, [inert]") || !el.getClientRects().length) continue;
    if (el.closest(".pick:has(button:disabled), .off, .set:has(:disabled)") || el.closest("details:not([open])") && !el.closest("summary")) continue;
    const mine = light(rgb(getComputedStyle(el).color)), ratio = (Math.max(mine, back) + .05) / (Math.min(mine, back) + .05);
    if (ratio < 3) wrong.push("hard to read (" + ratio.toFixed(1) + "): " + el.textContent.slice(0, 40));
  }
  return wrong;
}"""


def git(env, folder, *args):
    subprocess.run(["git", "-C", str(folder), *args], env=env, check=True)


def repository(env, folder, branch="main", *branches):
    folder.mkdir(parents=True)
    git(env, folder, "init", "-q", "-b", branch)
    (folder / "README.md").write_text(f"# {folder.name}\n", encoding="utf-8")
    git(env, folder, "add", ".")
    git(env, folder, "commit", "-q", "-m", "Initial")
    for name in branches:
        git(env, folder, "branch", name)


class Tour:
    def __init__(self, page, root, env, language):
        self.page, self.root, self.env, self.ko = page, root, env, language == "ko"
        self.line = page.locator(".dialog").get_by_role("combobox")
        self.rows = page.locator(".dialog [role=option]")
        self.chosen = page.locator(".dialog [role=option][aria-selected=true]")

    def t(self, en, ko):
        return ko if self.ko else en

    def shot(self, name):
        if not (folder := os.environ.get("WORKY_SHOTS")):
            return
        self.page.wait_for_timeout(250)
        # Of a window what is around it does not matter.
        box = self.page.locator(".dialog, .start-options").last
        clip = None
        if box.count() and not name.startswith("failure"):
            at, size = box.bounding_box(), self.page.viewport_size
            left, top = max(0, at["x"] - 32), max(0, at["y"] - 32)
            clip = {"x": left, "y": top, "width": min(size["width"], at["x"] + at["width"] + 32) - left, "height": min(size["height"], at["y"] + at["height"] + 32) - top}
        self.page.screenshot(path=str(Path(folder) / f"{name}-{'ko' if self.ko else 'en'}.png"), clip=clip)

    def look(self, name):
        """Has a picture taken of what is open, and checks how it is drawn in each theme."""
        self.shot(name)
        for theme in THEMES:
            self.page.evaluate("theme => { document.documentElement.dataset.theme = theme }", theme)
            self.page.wait_for_timeout(60)  # until the colours have changed
            wrong = self.page.evaluate(LOOK)
            assert not wrong, (name, theme, wrong)
            if theme == "paper":
                self.shot(name + "-paper")

    def shot_of(self, selector, name):
        """The same part of the window in the light theme, where colours are hardest to get right."""
        self.page.evaluate("document.documentElement.dataset.theme = 'paper'")
        expect(self.page.locator(selector).first).to_be_visible()
        self.shot(name)
        self.page.evaluate("document.documentElement.dataset.theme = 'ink'")

    def press(self, *keys):
        for key in keys:
            self.page.keyboard.press(key)

    def sidebar(self):
        """Has the list of tasks in sight, for which a narrow window has not always room."""
        if not self.page.locator(".side-list").count():
            self.page.get_by_role("button", name=self.t("Show the sidebar", "사이드바 열기"), exact=True).click()

    def closed(self):
        expect(self.page.locator(".dialog")).to_have_count(0)

    def choose(self, text):
        """Goes down to a row with the arrow keys, and takes it."""
        self.rows.filter(has_text=re.compile(text)).first.wait_for()
        for _ in range(30):
            if re.search(text, self.chosen.inner_text()):
                return self.press("Enter")
            self.press("ArrowDown")
        raise AssertionError(f"no row like {text}: {self.rows.all_inner_texts()}")

    def check_tab(self):
        """Tab goes round inside of what is open, and to everything in it once."""
        seen = []
        for _ in range(40):
            self.press("Tab")
            here = self.page.evaluate("""() => { const el = document.activeElement, box = [...document.querySelectorAll(".popover, .dialog")].at(-1);
              return box.contains(el) ? [...box.querySelectorAll("*")].indexOf(el) : -1; }""")
            assert here >= 0, "Tab leads out of what is open"
            if here in seen:
                break
            seen.append(here)
        assert here == seen[0], "Tab does not go round"
        return len(seen)

    # ---- Adding a project

    def projects(self):
        page, t = self.page, self.t
        opener = page.locator(".home-row", has_text=t("Add project", "프로젝트 추가"))
        expect(opener).to_be_enabled()
        opener.focus()
        self.press("Enter")
        expect(self.line).to_be_focused()
        # The folders worked in, the latest first. What is gone is not among them.
        expect(self.rows.nth(2)).to_contain_text("blog")
        expect(self.rows).to_have_count(6)
        expect(self.chosen).to_contain_text("mobile-app")
        self.look("win-project")
        self.check_tab()
        self.press("Escape")
        self.closed()
        expect(opener).to_be_focused()

        # The first project, by its path.
        self.press("Enter")
        self.line.fill("~/projects/")
        expect(self.rows.filter(has_text="shop-admin")).to_have_count(1)
        self.look("win-path")
        self.choose("^shop-admin")
        self.closed()
        expect(page.locator(".task[aria-current]")).to_have_count(1)

        # By name. What has been added is said to be.
        self.press("Control+o")
        self.line.fill("shop")
        expect(self.rows.filter(has_text="shop-theme")).to_contain_text("main")
        expect(self.rows.filter(has_text="shop-admin")).to_contain_text(t("Added", "추가됨"))
        expect(self.rows.filter(has_text="old-shop")).to_have_count(1)
        expect(page.locator(".dialog .mark")).to_have_count(0)
        expect(self.rows).to_have_count(3)
        self.look("win-find")
        self.line.fill("shop th")
        expect(self.rows).to_have_count(1)
        # An address, and where its copy goes.
        self.line.fill("https://github.com/example/storefront.git")
        expect(self.rows).to_have_count(2)
        expect(self.chosen).to_contain_text("~/projects/storefront")
        self.look("win-clone")
        self.line.fill("https://name:secret@github.com/example/storefront.git")
        expect(page.locator(".dialog [role=alert]")).to_be_visible()
        self.line.fill("")
        self.choose(t("Clone a repository", "저장소 복제"))
        expect(self.rows).to_have_count(0)
        self.look("win-clone-start")
        # A server that says nothing. The window can be closed, and is told how it went.
        with socket.socket() as silent:
            silent.bind(("127.0.0.1", 0))
            silent.listen()
            self.line.fill(f"https://127.0.0.1:{silent.getsockname()[1]}/example/storefront.git")
            self.press("Enter")
            expect(self.rows).to_contain_text(t("Cloning", "복제 중"))
            self.look("win-cloning")
            self.press("Escape")
            self.closed()
            expect(page.locator(".notice")).to_contain_text(t("in the background", "백그라운드에서"))
        expect(page.locator(".notice.failed")).to_be_visible()
        assert not (self.root / "projects/storefront").exists()

        # A new one. Backspace leads back.
        self.press("Control+o")
        self.choose(t("Create a repository", "새 저장소"))
        self.line.fill("coupon-service")
        expect(self.rows).to_have_count(3)
        self.look("win-new")
        self.line.fill("")
        self.press("Backspace")
        expect(self.rows).to_have_count(6)
        # A folder that is no repository, and one that has several.
        self.line.fill("~/projects/design-n")
        expect(self.chosen).to_contain_text("design-notes")
        self.press("Enter")
        expect(self.line).to_have_value("~/projects/design-notes/")
        self.choose(t("Choose this folder", "이 폴더 선택"))
        expect(self.chosen).to_contain_text(t("Make it a repository", "저장소로 만들고 추가"))
        self.look("win-plain")
        self.choose(t("Parent folder", "상위 폴더"))
        expect(self.line).to_have_value("~/projects/")
        self.line.fill("~/work/")
        self.choose(t("Choose this folder", "이 폴더 선택"))
        boxes = page.locator(".dialog input[type=checkbox]")
        expect(boxes).to_have_count(4)
        expect(boxes.first).to_be_focused()
        for name in ("storefront", "shop-theme"):
            page.get_by_label(name).focus()
            self.press("Space")
        expect(page.locator(".dialog button[type=submit]")).to_have_text(t("Add 2", "2개 추가"))
        self.look("win-many")
        self.check_tab()
        self.press("Enter")
        self.closed()
        for name in ("storefront", "shop-theme", "shop-admin"):
            expect(page.locator(".project-fold", has_text=name)).to_have_count(1)

    # ---- A task

    def task(self):
        page, t = self.page, self.t
        page.locator(".project-fold", has_text="shop-admin").focus()
        head = page.locator(".project-head", has=page.locator(".project-fold", has_text="shop-admin"))
        head.locator(".ib").focus()
        self.press("Enter")
        expect(self.line).to_be_focused()
        self.line.fill("feat/partial-refund")
        expect(page.locator(".chip", has_text="shop-admin")).to_be_visible()
        self.look("win-task")
        assert self.check_tab() == 5
        self.line.fill("feat")
        expect(self.rows).to_have_count(3)
        self.look("win-task-like")
        self.line.fill("feat/partial-refund")
        # What it is started with.
        page.locator(".dialog .chip").last.focus()
        self.press("Enter")
        options = page.locator(".popover")
        expect(options.get_by_role("radio", name=t("Default model", "기본 모델"))).to_be_focused()
        self.press("ArrowDown", "ArrowDown", "Enter")
        expect(options.get_by_role("radio", name="Opus", exact=True)).to_be_checked()
        for _ in range(30):
            if page.evaluate("document.activeElement.closest('[aria-label=Effort]') !== null"):
                break
            self.press("ArrowDown")
        # It starts at the one that Opus uses by itself.
        expect(options.get_by_role("radio", name="medium", exact=True)).to_be_checked()
        self.press("ArrowRight", "Enter")
        expect(options.get_by_role("radio", name="high", exact=True)).to_be_checked()
        self.look("win-task-open")
        self.check_tab()
        self.press("Escape")
        expect(options).to_have_count(0)
        expect(page.locator(".dialog .chip").last).to_be_focused()
        expect(page.locator(".dialog .chip").last).to_contain_text("Opus · high")
        self.line.focus()
        self.press("Enter")
        self.closed()
        line = page.get_by_label(t("Request", "작업 요청"), exact=True)
        expect(line).to_be_focused()
        self.shot("win-empty")
        page.get_by_role("button", name=t("New tab", "새 탭"), exact=True).focus()
        self.press("Enter")
        page.get_by_role("menuitem", name=t("Open with options", "옵션 바꿔서 열기")).focus()
        self.press("Enter")
        expect(options.get_by_role("radio", name="Opus", exact=True)).to_be_focused()
        expect(options.get_by_role("button", name=t("Open", "열기"), exact=True)).to_be_enabled()
        self.look("win-launch")
        # An own command, which Escape takes back without closing the list.
        options.get_by_role("button", name=t("Edit the command", "명령 직접 수정")).focus()
        self.press("Enter")
        own = options.get_by_label(t("Command", "실행 명령"), exact=True)
        expect(own).to_be_focused()
        expect(own).to_have_value("claude --model opus --effort high")
        self.press("Escape")
        expect(own).to_have_count(0)
        self.press("Escape")
        expect(options).to_have_count(0)

    # ---- Changes

    def sync(self):
        page, t = self.page, self.t
        shop = self.root / "projects/shop-admin.worktrees/feat-partial-refund"
        listed = page.locator(".popover.for-commits")
        main = listed.locator(".btn").last
        # In a narrow window one of the panels makes room for the other.
        self.press("Control+Shift+g")

        def refresh():
            page.get_by_role("button", name=t("Refresh", "새로 고침"), exact=True).click()

        def commit(folder, name, text):
            (folder / name).write_text(text + "\n", encoding="utf-8")
            git(self.env, folder, "add", ".")
            git(self.env, folder, "commit", "-q", "-m", text)

        commit(shop, "reasons.txt", t("Add the reasons for a refund", "환불 사유 목록 추가"))
        commit(shop, "refund.txt", t("Split refunds into full and partial ones", "환불을 전액과 부분으로 나누기"))
        refresh()
        opener = page.locator(".sync")
        expect(opener).to_have_text(t("Push branch", "브랜치 푸시"))
        opener.focus()
        self.press("Enter")
        expect(main).to_have_text(t("Push 2 commits", "커밋 2개 푸시"))
        expect(main).to_be_focused()
        self.look("win-sync")
        self.check_tab()
        self.press("Escape")
        expect(opener).to_be_focused()
        self.press("Enter")
        expect(main).to_be_focused()
        self.press("Enter")
        expect(page.locator(".notice")).to_contain_text(t("Pushed", "푸시했습니다"))
        # Somebody else works on it as well.
        other = self.root / "other"
        git(self.env, self.root, "clone", "-q", "-b", "feat/partial-refund", str(self.root / "remote.git"), str(other))
        commit(other, "settlement.txt", t("Take refunds off the total", "정산 합계에서 환불액 빼기"))
        git(self.env, other, "push", "-q")
        git(self.env, shop, "fetch", "-q")
        (shop / "README.md").write_text("# changed\n", encoding="utf-8")
        refresh()
        expect(opener).to_have_text(t("Pull 1", "풀 1"))
        opener.focus()
        self.press("Enter")
        expect(main).to_have_text(t("Pull 1 commit", "커밋 1개 풀 받기"))
        expect(main).to_be_disabled()
        self.look("win-sync-pull")
        self.press("Escape")
        commit(shop, "README.md", t("Say what is refunded", "환불 대상 안내"))
        refresh()
        expect(opener).to_have_text(t("Sync", "동기화"))
        opener.focus()
        self.press("Enter")
        expect(main).to_have_text(t("Merge in a terminal", "터미널에서 병합"))
        self.look("win-sync-both")
        # Another remote.
        listed.locator(".chip").focus()
        self.press("Enter")
        page.get_by_role("menuitem", name=t("Add a remote", "원격 추가")).focus()
        self.press("Enter")
        address = page.locator(".dialog").get_by_label(t("Address", "주소"), exact=True)
        expect(address).to_be_focused()
        expect(page.locator(".dialog").get_by_label(t("Name", "이름"), exact=True)).to_have_value("upstream")
        self.look("win-remote")
        self.press("Escape")
        self.closed()

    # ---- Questions of agents, and tasks beside each other

    def ask_for(self, text):
        """Has Codex, or rather what stands in for it, do something in the task that is open."""
        page, t = self.page, self.t
        line = page.get_by_label(t("Request", "작업 요청"), exact=True)
        chip = page.locator(".say-foot .chip")
        if "Codex" not in chip.inner_text():
            chip.click()
            page.locator(".popover").get_by_role("radio", name="Codex CLI").click()
            self.press("Escape")
        line.fill(text)
        return line

    def new_task(self, branch):
        self.sidebar()
        # Not with its shortcut: a terminal keeps that for the program in it.
        self.page.locator(".project-head", has=self.page.locator(".project-fold", has_text="shop-admin")).locator(".ib").focus()
        self.press("Enter")
        self.line.fill(branch)
        self.press("Enter")
        self.closed()
        expect(self.page.get_by_label(self.t("Request", "작업 요청"), exact=True)).to_be_focused()

    def questions(self):
        page, t = self.page, self.t
        asked = page.locator(".questions:not(.progress)")
        reply = page.get_by_label(t("Answer", "답변"), exact=True)
        self.new_task("feat/csv-export")
        self.ask_for(t("Prepare the export & %PATH%", "주문 목록 내보내기 요청 & %PATH%")).press("Enter")
        expect(asked).to_contain_text("1")
        self.new_task("docs/install")
        self.ask_for(t("In parallel\n- README.md: Update the introduction and choose the language\n- guide.md: Write the guide",
                       "병렬로 처리해줘\n- README.md: 소개 수정 및 언어 선택\n- guide.md: 가이드 작성"))
        expect(page.locator(".say-foot")).to_contain_text(t("2 edits on separate branches", "작업 2개를 별도 브랜치에서 진행"))
        self.shot("parallel-request")
        self.press("Enter")
        # With several of them the row lists them, and each leads to its task.
        self.sidebar()
        expect(asked.locator(".num")).to_have_text("2", timeout=120000)
        page.wait_for_timeout(1500)
        page.mouse.move(600, 500)
        asked.focus()
        self.press("Enter")
        rows = page.locator(".popover .row")
        expect(rows).to_have_count(2)
        expect(rows.first).to_be_focused()
        self.look("win-decision")
        self.press("Tab", "Enter")
        expect(page.locator(".popover")).to_have_count(0)
        expect(reply).to_be_focused()
        self.shot("win-answer")
        self.shot_of(".asked", "win-answer-paper")
        page.keyboard.type(t("English", "한국어"))
        self.press("Enter")
        expect(asked.locator(".num")).to_have_text("1")
        going = page.locator(".questions.progress")
        going.focus()
        self.press("Enter")
        run = page.locator(".popover .run")
        expect(run.locator(".work-step .passed")).to_have_count(3, timeout=120000)
        updates = run.locator(".worker-updates summary")
        updates.focus()
        self.press("Enter")
        self.look("win-runs")
        run.locator("header button").focus()
        self.press("Enter")
        page.get_by_role("menuitem", name=t("Release worktrees", "작업 폴더 예약 해제")).focus()
        self.press("Enter")
        expect(going).to_have_count(0)
        # The one that is left leads there at once.
        self.press("Escape")
        asked.focus()
        self.press("Enter")
        expect(reply).to_be_focused()
        page.keyboard.type("CSV & %PATH%")
        self.press("Enter")
        expect(asked).to_have_count(0)

    # ---- Questions before something happens

    def confirmations(self):
        page, t = self.page, self.t
        row = page.locator(".task[aria-current]")
        self.sidebar()

        def from_menu(name):
            row.focus()
            row.click(button="right")
            page.get_by_role("menuitem", name=name).focus()
            self.press("Enter")

        from_menu(t("Delete task", "작업 삭제"))
        expect(page.locator(".dialog .btn.del")).to_have_text(t("Delete", "삭제"))
        self.look("win-delete")
        self.press("Enter")
        self.closed()
        expect(row).to_be_focused()
        # In place of its name, in the list.
        from_menu(t("Rename", "이름 바꾸기"))
        name = page.locator(".side").get_by_label(t("Name", "이름"), exact=True)
        expect(name).to_be_focused()
        name.fill(t("Rebuild the refunds", "환불 절차 다시 만들기"))
        self.shot("win-rename")
        self.press("Enter")
        expect(name).to_have_count(0)
        expect(row).to_contain_text(t("Rebuild the refunds", "환불 절차 다시 만들기"))
        expect(row).to_be_focused()
        # A file, whose ending is not selected.
        self.press("Control+p")
        file = page.locator('.node[title="reasons.txt"]')
        file.focus()
        file.click(button="right")
        page.get_by_role("menuitem", name=t("Rename", "이름 바꾸기")).focus()
        self.press("Enter")
        name = page.locator(".right").get_by_label(t("Name", "이름"), exact=True)
        assert name.evaluate("el => el.value.slice(el.selectionStart, el.selectionEnd)") == "reasons"
        page.keyboard.type("why")
        self.press("Enter")
        expect(page.locator('.node[title="why.txt"]')).to_have_count(1)
        page.locator('.node[title="why.txt"]').click()
        page.locator(".cm-content").click()
        page.keyboard.type("x")
        page.locator(".tab.front .tab-close.dirty").wait_for()
        self.press("Control+w")
        expect(page.locator(".dialog button[type=submit]")).to_be_focused()
        self.look("win-unsaved")
        self.check_tab()
        page.get_by_role("button", name=t("Don't save", "저장 안 함")).focus()
        self.press("Enter")
        self.closed()
        # A session that runs.
        page.get_by_role("button", name=t("New tab", "새 탭"), exact=True).click()
        page.get_by_role("menuitem", name=re.compile("^" + t("Terminal ?[A-Z]", "터미널"))).first.click()
        page.locator(".xterm-screen").wait_for()
        page.locator(".tab.front .tab-close").click()
        self.look("win-end")
        self.press("Enter")
        self.closed()
        expect(page.locator(".group.main .tab")).to_have_count(0)


def main():
    for language, size in (("ko", (1280, 800)), ("en", (900, 620))):
        with tempfile.TemporaryDirectory(prefix="worky-windows-", ignore_cleanup_errors=True) as tmp:
            root = Path(tmp).resolve()
            binary = os.environ.get("WORKY_TEST_DAEMON")
            if not binary:
                binary = root / ("workyd.exe" if os.name == "nt" else "workyd")
                subprocess.run(["go", "build", "-o", binary, "./cmd/workyd"], cwd=REPO / "daemon", check=True)
            config = root / ".gitconfig"
            config.write_text("[user]\n name = Test\n email = test@example.invalid\n[core]\n autocrlf = false\n", encoding="utf-8")
            env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "CLAUDE", "ANTHROPIC", "CODEX", "OPENAI"))}
            env.update(HOME=str(root), USERPROFILE=str(root), GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=str(config))
            agent_fixtures.install(root, env, Path(binary))
            repository(env, root / "projects/shop-admin", "main", "feat/bulk-refund", "feat/coupon-rules")
            git(env, root, "init", "-q", "--bare", "-b", "main", str(root / "remote.git"))
            git(env, root / "projects/shop-admin", "remote", "add", "origin", str(root / "remote.git"))
            git(env, root / "projects/shop-admin", "push", "-q", "-u", "origin", "main")
            for name, branch in (("projects/mobile-app", "develop"), ("projects/api-server", "main"), ("projects/blog", "main"), ("work/storefront", "main"),
                                 ("work/shop-theme", "main"), ("work/legacy-api", "main"), ("work/clients/theme", "main")):
                repository(env, root / name, branch)
            for name in ("projects/archive/2024", "projects/design-notes", "backup/old-shop"):
                (root / name).mkdir(parents=True)
            # What Claude remembers of where it has worked.
            (root / ".claude").mkdir(exist_ok=True)
            worked = [root / name for name in ("projects/mobile-app", "projects/storefront-that-is-gone", "projects/api-server/", "projects/blog")]
            (root / ".claude/.claude.json").write_text(json.dumps({"projects": {str(path): {} for path in worked}}), encoding="utf-8")
            for days, name in enumerate(("mobile-app", "api-server", "blog")):
                for file in ("index", "HEAD", "logs/HEAD"):
                    when = (root / "projects" / name / ".git" / file).stat().st_mtime - days ** 3 * 2 * 86400
                    os.utime(root / "projects" / name / ".git" / file, (when, when))
            with frontend() as origin, sync_playwright() as pw:
                browser = pw.chromium.launch(executable_path=os.environ.get("WORKY_BROWSER"))
                expect.set_options(timeout=30000)
                errors, daemon = [], Daemon(binary, origin, root / "config", env)
                try:
                    page = browser.new_context(locale=language, reduced_motion="reduce", viewport=dict(zip(("width", "height"), size))).new_page()
                    page.set_default_timeout(30000)
                    page.on("pageerror", lambda e: errors.append(e.stack))
                    page.goto(daemon.url(origin))
                    tour = Tour(page, root, env, language)
                    try:
                        for part in (tour.projects, tour.task, tour.sync, tour.confirmations, tour.questions):
                            part()
                            print(language, part.__name__, "passed", flush=True)
                        assert not errors, errors
                    except Exception:
                        tour.shot("failure")
                        print("Page errors:", errors)
                        raise
                finally:
                    browser.close()
                    if daemon.proc.poll() is None:
                        daemon.kill()
    print("windows: ok")


if __name__ == "__main__":
    main()
