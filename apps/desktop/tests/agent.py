"""Go through the agent view with a stand-in for Claude Code, and for Codex if
the daemon knows it.

The stand-ins are in the daemon's source and do what the real programs do when
they are sent certain words. No account is used, and nothing leaves the machine.
Needs what smoke.py needs, and Go. WORKY_TEST_DAEMON can be a daemon that was
built before, and WORKY_TEST_SOURCE the directory `daemon` that it was built from.
With names of parts, such as asks, only these are gone through, and with
WORKY_TEST_LANGUAGE, ko or en, only that one.
"""
import atexit
import base64
import functools
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

import agent_fixtures
from smoke import REPO, frontend
from team import Daemon, shot, weigh
from windows import LOOK

SOURCE = Path(os.environ.get("WORKY_TEST_SOURCE") or REPO / "daemon")
EXE = ".exe" if os.name == "nt" else ""
THEMES = ("charcoal", "black", "paper", "ink")

# Three by two.
PNG = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAIAAAASFvFNAAAAEElEQVR4nGM4EWUDQQxwFgBVZAg1k12VnwAAAABJRU5ErkJggg==")

# A connection of the test's own, from a page that the daemon allows.
CALL = """async ([url, token, method, params]) => {
  const ws = new WebSocket(url), ask = (id, method, params) => ws.send(JSON.stringify({ id, method, params }));
  try {
    await new Promise((done, failed) => { ws.onopen = done; ws.onerror = failed; });
    return await new Promise((done, failed) => {
      ws.onmessage = ({ data }) => {
        const got = typeof data === "string" ? JSON.parse(data) : {};
        if (got.error) failed(new Error(got.error.code + ": " + got.error.message));
        else if (got.id === 1) ask(2, method, params);
        else if (got.id === 2) done(got.result);
      };
      ws.onclose = () => failed(new Error("closed"));
      ask(1, "hello", { protocol: { min: 1, max: 1 }, token, client: { name: "test", version: "0" } });
    });
  } finally { ws.close(); }
}"""


def build(folder, package):
    subprocess.run(["go", "build", "-p", "2", "-o", str(folder), package], cwd=SOURCE, env={**os.environ, "GOMAXPROCS": "2"}, check=True)


@functools.cache
def programs():
    """Builds, once for all, what every world gets a copy of."""
    folder = Path(tempfile.mkdtemp(prefix="worky-agent-bin-"))
    atexit.register(shutil.rmtree, folder, ignore_errors=True)
    packages = {name: f"./internal/{name}test/{name}" for name in ("claude", "codex") if (SOURCE / f"internal/{name}test/{name}").is_dir()}
    if not os.environ.get("WORKY_TEST_DAEMON"):
        packages["workyd"] = "./cmd/workyd"
    with ThreadPoolExecutor(2) as pool:
        list(pool.map(lambda name: build(folder / (name + EXE), packages[name]), packages))
    return folder


class World:
    """A daemon with the stand-ins, and a repository with a session in it."""

    def __init__(self, root, origin, speed=2):
        self.root, self.origin = root, origin
        made = root / "bin"
        made.mkdir()
        binary = os.environ.get("WORKY_TEST_DAEMON") or programs() / ("workyd" + EXE)
        for name in ("claude" + EXE, "codex" + EXE):
            if (programs() / name).exists():
                shutil.copy(programs() / name, made)
        config = root / ".gitconfig"
        config.write_text("[user]\n name = Test\n email = test@example.invalid\n[core]\n autocrlf = false\n", encoding="utf-8")
        env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("GIT_", "CLAUDE", "ANTHROPIC", "CODEX", "OPENAI", "AI_AGENT", "ORCA", "OTEL"))}
        env.update(HOME=str(root), USERPROFILE=str(root), GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=str(config))
        # The daemon also asks other programs, for limits and accounts. It must find none of the real ones.
        agent_fixtures.install(root, env, Path(binary))
        homes = {"CLAUDE_CONFIG_DIR": "claude-home", "CLAUDE_CODE_TMPDIR": "tmp", "CODEX_HOME": "codex-home"}
        for name, folder in homes.items():
            (root / folder).mkdir()
            env[name] = str(root / folder)
        # What Codex has written down of its models.
        models = [{"slug": slug, "display_name": name, "visibility": "list", "default_reasoning_level": "low", "supported_reasoning_levels": [{"effort": e} for e in ("low", "high")]}
                  for slug, name in (("gpt-6.3-astra", "GPT-6.3 Astra"), ("gpt-6-luna", "GPT-6 Luna"))]
        (root / "codex-home/models_cache.json").write_text(json.dumps({"models": models}), encoding="utf-8")
        env.update(PATH=str(made) + os.pathsep + env["PATH"], WORKY_STANDIN_SPEED=str(speed))
        for name in ("claude", "codex", "agy", "gemini"):
            assert Path(shutil.which(name, path=env["PATH"])).is_relative_to(root), name + " is a real one"
        self.env = env
        self.repo = root / "shop"
        self.repo.mkdir()
        (self.repo / "README.md").write_text("# shop\n", encoding="utf-8")
        for args in (("init", "-q", "-b", "main"), ("add", "."), ("commit", "-qm", "Start")):
            subprocess.run(["git", "-C", self.repo, *args], env=env, check=True)
        self.daemon = Daemon(binary, origin, root / "config", env)

    def call(self, page, method, **params):
        token = (self.daemon.config / "token").read_text().strip()
        return page.evaluate(CALL, [f"ws://{self.daemon.addr}/v1/ws", token, method, params])

    def session(self, page, agent="claude", folder=None):
        more = {"claudeStatusLine": True} if agent == "claude" else {}
        id = self.call(page, "session.create", cwd=str(folder or self.repo), cols=120, rows=36, command=[agent], **more)["session"]["id"]
        for _ in range(100):
            if next(s for s in self.call(page, "session.list")["sessions"] if s["id"] == id).get("readable"):
                return id
            time.sleep(0.1)
        raise AssertionError("the conversation of the stand-in is not known")

    def trust(self, folder):
        """Has the stand-in for Codex know a folder, so that it does not ask about it."""
        (self.root / "codex-home/standin.json").write_text(json.dumps({"projects": {str(folder): {"trust_level": "trusted"}}}), encoding="utf-8")

    def close(self):
        if self.daemon.proc.poll() is None:
            self.daemon.kill()


class Tour:
    def __init__(self, page, world, language):
        self.page, self.world, self.ko = page, world, language == "ko"
        self.line = page.get_by_label(self.t("Message", "메시지"), exact=True)
        self.flow = page.get_by_role("region", name=self.t("Conversation", "대화"), exact=True)
        self.lines = self.flow.locator(".cli-line")
        self.work = page.locator(".cli-work")
        self.ask = page.locator(".cli-pick")
        self.picks = self.ask.locator(".row")
        self.dock = page.locator(".cli-dock")

    def t(self, en, ko):
        return ko if self.ko else en

    def press(self, *keys):
        for key in keys:
            self.page.keyboard.press(key)

    def tool(self, name):
        """The last line of a tool."""
        return self.lines.filter(has=self.page.locator(".cli-head b", has_text=re.compile(f"^{name}$"))).last

    def button(self, en, ko):
        return self.page.locator(".group.main").get_by_role("button", name=self.t(en, ko), exact=True)

    def seen(self, text):
        """Waits for something that may not stay for long."""
        self.page.wait_for_function("text => document.querySelector('.cli-lines').textContent.includes(text)", arg=text)

    def send(self, text):
        self.line.fill(text)
        self.line.press("Enter")
        expect(self.line).to_have_value("")

    def idle(self):
        """Waits until the turn is over."""
        expect(self.work).to_have_count(0)

    def look(self, name):
        """Has a picture taken, and checks how the view is drawn in each theme."""
        shot(self.page, f"agent-{name}-{'ko' if self.ko else 'en'}")
        for theme in THEMES:
            self.page.evaluate("theme => { document.documentElement.dataset.theme = theme }", theme)
            self.page.wait_for_timeout(150)  # until the colours have changed
            wrong = self.page.evaluate(LOOK, ".group.main .sheet")
            assert not wrong, (name, theme, wrong)
            if theme == "paper":
                shot(self.page, f"agent-{name}-paper-{'ko' if self.ko else 'en'}")

    def at_end(self):
        return self.flow.evaluate("e => e.scrollHeight - e.scrollTop - e.clientHeight < 3")

    # ---- The conversation

    def works(self):
        t = self.t
        expect(self.line).to_be_focused()
        self.send("work")
        expect(self.lines.first).to_contain_text("work")
        expect(self.work).to_be_visible()
        expect(self.button("Stop", "멈추기")).to_be_visible()
        # What a command puts out is there while it runs.
        self.seen("refund.test.ts")
        expect(self.tool("Update").locator(".cli-diff .in")).to_have_count(3)
        self.look("work")
        self.idle()
        expect(self.button("Stop", "멈추기")).to_have_count(0)
        assert self.at_end()
        # The two reads share a line. Of an edit there is what it changed.
        expect(self.tool("Read")).to_contain_text(t("2 files", "파일 2개"))
        # What changed was open until the agent said something about it.
        update = self.tool("Update")
        expect(update.locator(".cli-diff")).to_have_count(0)
        update.locator("button.cli-head").click()
        expect(update.locator(".cli-diff .in")).to_have_count(3)
        expect(update.locator(".cli-diff .out")).to_have_count(1)
        update.locator("button.cli-head").click()
        expect(self.tool("Update Todos").locator(".cli-tick.did")).to_have_count(2)
        # Done, the command is folded. What was said is laid out.
        bash = self.tool("Bash").locator("button.cli-head")
        expect(bash).to_have_attribute("aria-expanded", "false")
        expect(self.lines.last.locator(".talk li")).to_have_count(2)
        expect(self.lines.last.locator(".talk b")).to_have_text("amount")
        bash.focus()
        self.press("Enter")
        expect(self.tool("Bash")).to_contain_text("Tests  13 passed")
        expect(self.tool("Bash").locator(".g").first).to_have_text("✓")
        self.press("Enter")
        # Everything, with times, and as it was.
        self.line.focus()
        self.press("Control+o")
        expect(self.button("Open everything", "전부 펼치기")).to_have_attribute("aria-pressed", "true")
        expect(self.lines.locator(".cli-head b", has_text=re.compile("^Read$"))).to_have_count(2)
        expect(self.tool("Read")).to_contain_text(re.compile(r"\d\d:\d\d:\d\d"))
        expect(self.page.locator(".dialog")).to_have_count(0)
        self.look("everything")
        self.press("Control+o")
        expect(self.tool("Read")).to_contain_text(t("2 files", "파일 2개"))
        # Elsewhere the same keys add a project.
        self.page.locator(".side .task").first.focus()
        self.press("Control+o")
        expect(self.page.locator(".dialog")).to_have_count(1)
        self.press("Escape")
        self.line.focus()

    def fails(self):
        self.send("fail")
        expect(self.tool("Bash")).to_contain_text(self.t("exit code 2", "종료 코드 2"))
        # It is open by itself, with the first lines and what brings the others.
        more = self.tool("Bash").get_by_role("button", name=re.compile(self.t("more lines", "줄 더 보기")))
        expect(more).to_be_visible()
        expect(self.tool("Bash").locator(".r")).to_have_count(1)
        self.idle()
        self.look("failed")
        more.click()
        expect(self.tool("Bash")).to_contain_text("at line 38")
        self.send("tools")
        self.idle()
        expect(self.tool("sentry")).to_contain_text("MCP")
        expect(self.tool("BrandNewTool")).to_be_visible()
        # A text that was cut comes whole.
        self.send("long 9")
        self.idle()
        self.lines.last.get_by_role("button", name=self.t("More", "더 보기"), exact=True).click()
        expect(self.lines.last).to_contain_text("Line 9.")

    # ---- What it asks

    def asks(self):
        page, t = self.page, self.t
        # Who has just sent a message types no more, and can answer soon.
        self.send("ask")
        expect(self.ask).to_be_visible()
        page.wait_for_timeout(600)
        self.press("1")
        expect(self.ask).to_have_count(0, timeout=3000)
        self.idle()
        # Typed when the ask comes: it goes on into the message, and Enter gives no answer.
        self.send("ask")
        self.line.press_sequentially("and then ", delay=20)
        expect(self.ask).to_be_visible()
        # Only from here on it is sure that the keys meet the ask.
        self.press("1", "Enter", "y", "Enter")
        page.wait_for_timeout(300)
        expect(self.ask).to_be_visible()
        expect(self.ask).to_contain_text(t("Run this Bash command?", "Bash 명령을 실행할까요?"))
        expect(self.picks).to_have_count(4)
        expect(self.picks.nth(1)).to_contain_text("pnpm test")
        # After a moment the ask has the keys.
        expect(self.picks.first).to_be_focused()
        self.look("ask")
        self.press("ArrowDown", "ArrowDown")
        expect(self.picks.nth(2)).to_be_focused()
        self.press("Escape")
        own = self.ask.locator("textarea")
        expect(own).to_be_focused()
        own.fill("run all of them")
        # Files would go along with the next message, so they wait for the answer.
        self.hand("paste", ["shot.png", "image/png", base64.b64encode(PNG).decode()])
        expect(page.get_by_text(t("Answer first.", "먼저 답한 뒤에"))).to_be_visible()
        expect(own).to_be_focused()
        # What is written is there again after a look at something else.
        size = page.viewport_size
        page.set_viewport_size({"width": 1280, "height": 800})
        page.locator(".node", has_text="README.md").click()
        expect(page.locator(".md-body")).to_be_visible()
        self.back()
        page.set_viewport_size(size)
        expect(own).to_have_value("run all of them")
        own.focus()
        self.press("Enter")
        expect(self.ask).to_have_count(0)
        self.idle()
        expect(self.tool("Bash")).to_contain_text(t("Declined", "거절함"))
        # What was typed is still there, with the keys that did not answer.
        expect(self.line).to_be_focused()
        assert self.line.input_value().startswith("and then "), self.line.input_value()
        self.line.fill("")

        # A yes with a number, and it holds for the command it was shown for.
        self.send("ask")
        expect(self.picks.first).to_be_focused()
        page.wait_for_timeout(600)
        self.press("1")
        expect(self.ask).to_have_count(0)
        self.idle()
        expect(self.lines.last).to_contain_text("Done.")

    def questions(self):
        page, t = self.page, self.t
        self.send("question")
        expect(self.ask).to_contain_text("When should a refund count?")
        expect(self.ask.get_by_role("tab")).to_have_count(2)
        expect(self.picks).to_have_count(3)
        expect(self.picks.first).to_be_focused()
        self.look("question")
        page.wait_for_timeout(600)
        self.press("2")
        # The other one takes several, and is sent when all have an answer.
        expect(self.ask).to_contain_text("Who gets a mail?")
        send = self.ask.locator("[data-send]")
        expect(send).to_be_disabled()
        self.press("1", "2")
        expect(self.ask.locator(".cli-tick.did")).to_have_count(2)
        self.look("question-many")
        expect(send).to_be_enabled()
        send.focus()
        self.press("Enter")
        expect(self.ask).to_have_count(0)
        self.idle()
        expect(self.tool("AskUserQuestion")).to_contain_text("On the day of the order")
        expect(self.tool("AskUserQuestion")).to_contain_text("The shop")
        # In the user's own words.
        self.send("question")
        expect(self.picks.first).to_be_focused()
        page.wait_for_timeout(600)
        self.press("3")
        self.ask.locator("textarea").fill("At the end of the year")
        self.press("Enter")
        expect(self.ask).to_contain_text("Who gets a mail?")
        self.press("1")
        send.focus()
        self.press("Enter")
        expect(self.ask).to_have_count(0)
        self.idle()
        expect(self.tool("AskUserQuestion")).to_contain_text("At the end of the year")

        self.send("plan")
        expect(self.ask).to_contain_text("Take an amount")
        expect(self.ask.locator("li")).to_have_count(2)
        expect(self.picks.first).to_be_focused()
        self.look("plan")
        page.wait_for_timeout(600)
        self.press("Enter")
        expect(self.ask).to_have_count(0)
        self.idle()

        # Only the terminal knows how. The way there is one key.
        self.send("mute")
        expect(self.ask).to_contain_text(t("Answer in the terminal", "터미널에서 답하기"))
        expect(self.picks.first).to_be_focused()
        self.look("mute")
        page.wait_for_timeout(600)
        self.press("Enter")
        expect(page.locator(".xterm-screen")).to_be_visible()
        page.wait_for_timeout(500)
        self.press("Enter")
        page.wait_for_timeout(500)
        self.button("Show the terminal", "터미널로 보기").click()
        self.idle()
        expect(self.lines.last).to_contain_text("Then I will do it that way.")

    # ---- What runs beside it

    def agents(self):
        page, t = self.page, self.t
        self.send("agents")
        fold = page.locator(".kids-fold")
        expect(fold).to_contain_text("2")
        expect(page.locator(".kid")).to_have_count(0)
        # One of them asks, by its name.
        expect(self.ask).to_contain_text("git log --oneline -3")
        expect(self.ask.locator(".id")).to_have_text(re.compile("^explore-[0-9a-f]{4}$"))
        fold.focus()
        self.press("Enter")
        kids = page.locator(".kid")
        expect(kids).to_have_count(2)
        expect(kids.filter(has_text=t("Needs input", "답변 대기"))).to_have_count(1)
        self.look("agents-ask")
        # The ask does not take the focus from the list.
        expect(fold).to_be_focused()
        self.picks.first.click()
        expect(self.ask).to_have_count(0)
        expect(kids.filter(has_text=t("Needs input", "답변 대기"))).to_have_count(0)
        # The turn is over, and they go on: there is nothing to interrupt.
        expect(self.lines.last).to_contain_text("Both are on their way.")
        expect(self.button("Stop", "멈추기")).to_have_count(0)
        expect(self.tool("Explore")).to_contain_text(t("2 agents", "에이전트 2개"))
        # From the list on the left to what one does.
        kids.first.click()
        expect(self.dock.locator(".row")).to_have_count(2)
        expect(self.dock.locator(".cli-peek")).to_contain_text("Read src/orders/part")
        self.look("agents")
        self.dock.get_by_role("button", name=t("Show all of it", "전체 보기")).click()
        whole = page.get_by_role("region", name=re.compile("^explore-"))
        expect(whole).to_contain_text("Find every place that calls refund().")
        self.look("agent-whole")
        self.line.focus()
        self.press("Escape")
        expect(whole).to_have_count(0)
        expect(self.flow).to_be_visible()
        # The button under the input closes the list, and the keyboard goes through it.
        lists = page.locator(".cli-status").get_by_role("button", name=t("2 agents", "에이전트 2"))
        lists.focus()
        self.press("Enter")
        expect(self.dock).to_have_count(0)
        self.press("Enter")
        expect(self.dock.locator(".row")).to_have_count(2)
        self.dock.locator(".row").first.focus()
        self.press("ArrowDown", "Enter")
        expect(self.dock.locator(".row").nth(1)).to_have_attribute("aria-expanded", "true")
        self.press("Escape")
        expect(self.dock).to_have_count(0)
        expect(self.line).to_be_focused()
        # It is remembered which task has it open.
        page.reload()
        expect(kids).to_have_count(2)
        for name in kids.locator(".cut").all_inner_texts():
            self.send("stop " + name)
            self.idle_turn()
        expect(kids).to_have_count(0)
        expect(fold).to_have_count(0)

    def idle_turn(self):
        """Waits until nothing can be interrupted. Subagents may still run."""
        expect(self.lines.last).to_contain_text(re.compile("I have stopped it|One of them is done"))
        expect(self.button("Stop", "멈추기")).to_have_count(0)

    def background(self):
        page, t = self.page, self.t
        self.send("background")
        expect(self.lines.last).to_contain_text("The server runs.")
        expect(self.tool("Bash")).to_contain_text(t("running for", "실행 중"))
        lists = page.locator(".cli-status").get_by_role("button", name=t("1 in the background", "백그라운드 1"))
        lists.click()
        self.dock.locator(".row", has_text="pnpm dev").click()
        peek = self.dock.locator(".cli-peek")
        expect(peek).to_contain_text(re.compile(r"part[4-9]\.ts"))
        expect(peek.locator(".raw")).to_have_count(4)
        self.look("background")
        # The commands do not stand in the list on the left.
        expect(page.locator(".kids-fold")).to_have_count(0)
        self.dock.get_by_role("button", name=t("Show all of it", "전체 보기")).click()
        whole = page.get_by_role("region", name="pnpm dev")
        expect(whole).to_contain_text("Local: http://localhost:5173/")
        self.look("background-whole")
        page.get_by_role("button", name=t("Back to the conversation", "대화로 돌아가기")).click()
        expect(self.dock.locator(".cli-peek")).to_be_visible()
        lists.click()
        self.send("stop pnpm dev")
        expect(self.lines.last).to_contain_text("I have stopped it.")
        expect(lists).to_have_count(0)

    # ---- What is sent to it

    def queue(self):
        page, t = self.page, self.t
        self.send("run 200")
        self.seen("part 3")
        self.send("one")
        self.send("two")
        waiting = page.locator(".cli-queue")
        expect(waiting).to_have_count(2)
        expect(waiting.first).to_contain_text(t("Sent when this is done", "지금 작업이 끝나면 보냅니다"))
        self.look("queue")
        # One is taken back, in front of what stands in the input.
        self.line.fill("and three")
        waiting.nth(1).get_by_role("button", name=t("Edit", "고치기")).click()
        expect(self.line).to_have_value("two\nand three")
        expect(waiting).to_have_count(1)
        expect(self.line).to_be_focused()
        # Read right away it cannot be taken back.
        self.line.fill("four")
        self.press("Control+Enter")
        expect(waiting).to_have_count(2)
        expect(waiting.filter(has_text="four").locator("button")).to_have_count(0)
        # One that waits can still be read right away, with its file, and another is not sent at all.
        self.line.fill("five")
        self.hand("paste", ["note.txt", "text/plain", 5])
        expect(page.locator(".carried").get_by_role("status")).to_have_count(0)
        self.line.press("Enter")
        five = waiting.filter(has_text="five")
        expect(five).to_contain_text(t("1 file", "파일 1개"))
        self.send("never")
        never = waiting.filter(has_text="never")
        never.get_by_role("button", name=t("Don't send", "보내지 않기")).click()
        expect(never).to_have_count(0)
        expect(self.line).to_have_value("")
        five.get_by_role("button", name=t("Send now", "바로 보내기")).click()
        expect(five).to_contain_text(t("Read soon", "곧 읽습니다"))
        expect(five.locator("button")).to_have_count(0)
        expect(self.line).to_have_value("")
        expect(self.line).to_be_focused()
        # The other one waits as before.
        expect(waiting.filter(has_text="one").get_by_role("button")).to_have_count(3)
        self.look("queue-now")
        # Escape ends the turn, and the ones that wait are read.
        self.press("Escape")
        expect(self.tool("Bash")).to_contain_text(t("Stopped", "멈춤"))
        expect(waiting).to_have_count(0)
        expect(self.lines.last).to_contain_text("You said:")
        self.idle()
        # Then Escape does nothing.
        self.press("Escape")
        # Shift and Enter begin another line.
        self.press("a", "Shift+Enter", "b")
        expect(self.line).to_have_value("a\nb")
        self.line.fill("")

    def commands(self):
        page, t = self.page, self.t
        rows = page.locator(".cli-list .row")
        self.line.press_sequentially("/com")
        expect(rows.first).to_contain_text("/compact")
        self.look("commands")
        self.press("Escape")
        expect(rows).to_have_count(0)
        self.press("Backspace")
        expect(rows.first).to_contain_text("/co")
        self.press("Tab")
        assert self.line.input_value().startswith("/co")
        self.line.fill("/compact")
        expect(rows.first).to_have_attribute("aria-selected", "true")
        self.press("Enter")
        expect(self.lines.filter(has_text=t("148k → 21k tokens", "148k → 21k 토큰")).last).to_be_visible()
        self.idle()
        self.send("/context")
        expect(self.lines.last).to_contain_text("Context usage")

    def pick(self, button, name):
        button.click()
        self.page.locator(".menu").get_by_role("menuitemradio", name=name, exact=True).click()
        expect(button).to_contain_text(name)
        expect(button).to_be_enabled()

    def greet(self, text):
        """Has it answer something, after which it has told its mode and its context."""
        self.send(text)
        expect(self.lines.last).to_contain_text("You said:")
        expect(self.lines.last).to_contain_text(text)
        self.idle()

    def settings(self):
        page, t = self.page, self.t
        self.greet("good morning")
        line, menu = page.locator(".cli-status"), page.locator(".menu")
        mode, model, context = line.locator("button.mode"), line.locator("button.cut"), line.locator("button.num")
        expect(mode).to_have_text(t("Manual mode", "수동 모드"))
        mode.click()
        expect(menu.get_by_role("menuitemradio")).to_have_text([t("Manual mode", "수동 모드"), t("Accept edits", "수정 자동 허용"), t("Plan mode", "계획 모드"), t("Auto mode", "자동 모드")])
        self.look("modes")
        self.press("Escape")
        self.pick(mode, t("Plan mode", "계획 모드"))
        self.pick(mode, t("Accept edits", "수정 자동 허용"))
        # This Claude has no auto mode. It is back in the one before, and it is not offered again.
        mode.click()
        menu.get_by_role("menuitemradio", name=t("Auto mode", "자동 모드")).click()
        expect(page.get_by_text(t("This mode is not available here.", "여기서는 쓸 수 없는 권한입니다."))).to_be_visible()
        expect(mode).to_have_text(t("Accept edits", "수정 자동 허용"))
        self.pick(mode, t("Manual mode", "수동 모드"))
        mode.click()
        expect(menu.get_by_role("menuitemradio")).to_have_count(3)
        self.press("Escape")
        self.pick(model, "Sonnet")
        expect(model).to_have_text("Sonnet 5.6 · high")
        self.pick(model, "low")
        # What it says of itself with the next message is the same.
        self.greet("good evening")
        expect(model).to_have_text("Sonnet 5.6 · low")
        expect(mode).to_have_text(t("Manual mode", "수동 모드"))
        assert not (self.world.root / "claude-home/default-model").exists(), "new sessions begin with another model"
        # A text in the input stays there.
        self.line.fill("mine")
        context.click()
        panel = page.get_by_role("dialog", name=t("Context", "컨텍스트"))
        rows = panel.locator(".context-row")
        expect(rows).to_have_count(9)
        expect(panel.locator("header")).to_contain_text("/ 1M")
        expect(rows.first).to_contain_text(t("System prompt", "시스템 프롬프트"))
        expect(rows.nth(6)).to_contain_text(t("Messages", "대화"))
        expect(panel.locator(".context-bar span")).to_have_count(9)
        # What a part consists of, with the tools of a server as one.
        servers = panel.get_by_role("button", name=t("MCP tools", "MCP 도구"))
        servers.click()
        expect(servers).to_have_attribute("aria-expanded", "true")
        expect(panel.locator(".context-items li").first).to_have_text("browser4.3k")
        self.look("context")
        # Nothing of it is in the conversation, and Enter does nothing where the panel opens.
        self.press("Escape")
        expect(panel).to_have_count(0)
        expect(context).to_be_focused()
        self.press("Enter")
        expect(rows).to_have_count(9)
        self.press("Enter")
        page.wait_for_timeout(300)
        expect(self.lines.last).to_contain_text("good evening")
        panel.get_by_role("button", name=t("Shorten the conversation", "대화 줄이기")).click()
        expect(panel).to_have_count(0)
        expect(self.lines.filter(has_text=t("148k → 21k tokens", "148k → 21k 토큰")).last).to_be_visible()
        expect(self.line).to_have_value("mine")
        self.line.fill("")
        self.idle()

    def terminal(self):
        page, t = self.page, self.t
        self.greet("good night")
        show = self.button("Show the terminal", "터미널로 보기")
        show.click()
        screen = page.locator(".xterm-screen")
        expect(screen).to_be_visible()
        expect(page.locator(".cli")).to_have_count(0)
        expect(show).to_have_attribute("aria-pressed", "true")
        expect(self.button("Open everything", "전부 펼치기")).to_have_count(0)
        # What is typed there and not sent would become part of a message.
        page.locator(".xterm-helper-textarea").focus()
        page.wait_for_timeout(300)
        page.keyboard.type("left over", delay=30)
        page.wait_for_timeout(500)
        show.click()
        expect(self.line).to_be_focused()
        # The model is chosen with a command, for which there is no room then either.
        page.locator(".cli-status button.cut").click()
        page.locator(".menu").get_by_role("menuitemradio", name="Haiku").click()
        strip = page.locator(".cli .strip")
        expect(strip).to_contain_text(t("text that was not sent", "보내지 않은 글"))
        expect(strip.get_by_role("button")).to_have_count(1)
        # Nor for the commands of the context, which stay out of what is being written.
        self.line.fill("hello")
        expect(page.locator(".cli-status button.cut")).to_be_enabled()
        page.locator(".cli-status button.num").click()
        page.locator(".popover").get_by_role("button", name=t("Start over", "대화 비우기")).click()
        expect(page.locator(".cli-status button.cut")).to_be_enabled()
        expect(strip.get_by_role("button")).to_have_count(1)
        expect(self.line).to_have_value("hello")
        self.line.focus()
        self.press("Enter")
        clear = page.get_by_role("button", name=t("Clear it and send", "지우고 보내기"))
        expect(clear).to_be_visible()
        # The message is not lost meanwhile.
        expect(self.line).to_have_value("hello")
        self.look("conflict")
        clear.click()
        expect(self.lines.last).to_contain_text("You said:")
        expect(self.lines.last).to_contain_text("hello")
        self.idle()
        # A menu there takes no message either. It is closed where it is.
        self.line.fill("/menu")
        self.press("Escape", "Enter")  # the first closes the list of commands
        expect(self.line).to_have_value("")
        page.wait_for_timeout(1500)
        self.line.fill("after the menu")
        self.press("Enter")
        strip = page.get_by_role("alert").filter(has_text=t("The terminal waits for something", "터미널이 입력을 기다리고 있습니다"))
        expect(strip).to_be_visible()
        expect(self.line).to_have_value("after the menu")
        strip.get_by_role("button").click()
        expect(screen).to_be_visible()
        page.locator(".xterm-helper-textarea").focus()
        page.wait_for_timeout(300)
        self.press("Escape")
        page.wait_for_timeout(500)
        show.click()
        expect(self.line).to_have_value("after the menu")
        self.press("Enter")
        expect(self.lines.last).to_contain_text("after the menu")
        self.idle()
        # The choice holds for the session while the app runs.
        show.click()
        page.get_by_role("button", name=t("New tab", "새 탭"), exact=True).click()
        page.get_by_role("menuitem", name=re.compile("^" + t("Terminal ?[A-Z]", "터미널"))).first.click()
        expect(show).to_have_count(0)
        page.locator(".group.main .tab").first.locator(".tab-main").click()
        expect(show).to_have_attribute("aria-pressed", "true")
        show.click()
        expect(self.line).to_be_focused()
        # The other tab is not in the way of what comes after this.
        tabs = page.locator(".group.main .tab")
        tabs.nth(1).locator(".tab-main").click()
        tabs.nth(1).locator(".tab-close").click()
        page.locator(".dialog .btn").last.click()
        expect(tabs).to_have_count(1)
        expect(self.line).to_be_focused()

    def hand(self, how, *files, text="", at=None):
        """Pastes or drops files the way a browser does: name, type and size of each."""
        self.page.evaluate("""([how, files, text, at]) => {
          const data = new DataTransfer();
          for (const [name, type, bytes] of files) data.items.add(new File([typeof bytes === "number" ? new Uint8Array(bytes) : Uint8Array.from(atob(bytes), (c) => c.charCodeAt(0))], name, { type }));
          if (text) data.setData("text/plain", text);
          const target = at ? document.querySelector(at) : document.activeElement;
          const options = { bubbles: true, cancelable: true };
          if (how === "paste") return target.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, ...options }));
          target.dispatchEvent(new DragEvent("dragover", { dataTransfer: data, ...options }));
          if (how === "drop") target.dispatchEvent(new DragEvent("drop", { dataTransfer: data, ...options }));
        }""", [how, files, text, at])

    def drawn(self, image):
        """Waits until a picture is really there, and returns how large it is by itself."""
        expect(image).to_be_visible()
        image.evaluate("async (e) => { await e.decode(); }")
        return image.evaluate("e => [e.naturalWidth, e.naturalHeight]")

    def files(self):
        page, t = self.page, self.t
        png = base64.b64encode(PNG).decode()
        carried = page.locator(".carried")
        one = lambda name: carried.filter(has_text=name)
        there = lambda name: expect(one(name).get_by_role("status")).to_have_count(0)
        # A picture from the clipboard goes to the agent's device first, wherever in the view the focus is.
        expect(page.locator(".cli-type").get_by_role("button", name=t("Attach files", "파일 첨부"))).to_be_visible()
        self.flow.focus()
        self.hand("paste", ["screen shot.png", "image/png", png])
        expect(one("screen shot.png")).to_be_visible()
        there("screen shot.png")
        assert self.drawn(one("screen shot.png").locator("img")) == [3, 2]
        expect(self.line).to_be_focused()
        # So does a text, which goes into the message.
        self.flow.focus()
        self.hand("paste", text="look at ")
        expect(self.line).to_have_value("look at ")
        # A spreadsheet has a picture of its cells beside them.
        self.line.focus()
        self.hand("paste", ["image.png", "image/png", png], text="a\tb")
        expect(carried).to_have_count(1)
        # Dropped, with a mark while they are held over the view. There are more than the daemon takes at a time, and one is large.
        self.hand("hold", ["a.txt", "text/plain", 5], at=".cli-flow")
        expect(page.locator(".cli-drop")).to_be_visible()
        self.look("drop")
        self.hand("drop", *[[f"note {i}.txt", "text/plain", 5] for i in range(10)], ["large.bin", "", 9 << 20], at=".cli-flow")
        expect(page.locator(".cli-drop")).to_have_count(0)
        expect(carried).to_have_count(12)
        there("large.bin")
        for i in range(1, 10):
            one(f"note {i}.txt").get_by_role("button", name=t(f"Leave out note {i}.txt", f"note {i}.txt 빼기")).click()
        expect(carried).to_have_count(3)
        # Elsewhere a file must not take the place of the app.
        assert page.evaluate("""() => { const data = new DataTransfer(); data.items.add(new File(["x"], "x.html"));
          return document.querySelector(".side").dispatchEvent(new DragEvent("drop", { dataTransfer: data, bubbles: true, cancelable: true })) === false; }""")
        # And with the button.
        with page.expect_file_chooser() as chooser:
            page.locator(".cli-type").get_by_role("button", name=t("Attach files", "파일 첨부")).click()
        chooser.value.set_files([{"name": "report.pdf", "mimeType": "application/pdf", "buffer": b"%PDF-1.4"}])
        there("report.pdf")
        # A very long text goes along as a file.
        self.hand("paste", text="long " * 12000, at=".cli-type textarea")
        there("pasted.txt")
        one("pasted.txt").get_by_role("button", name=t("Leave out pasted.txt", "pasted.txt 빼기")).click()
        self.look("file")
        self.line.fill("look at this")
        self.press("Enter")
        expect(self.lines.last).to_contain_text("You said:")
        expect(carried).to_have_count(0)
        # What was sent is there to be seen, and not where it is kept.
        mine = self.lines.filter(has=page.locator(".cli-me")).filter(has_text="look at this").last
        assert self.drawn(mine.locator(".shot img")) == [3, 2]
        expect(mine.locator(".chip-file")).to_have_text([re.compile("^note 0.txt"), re.compile("^large.bin"), re.compile("^report.pdf")])
        expect(mine).not_to_contain_text("[Image")
        expect(mine).not_to_contain_text("agent-files")
        self.idle()
        self.look("file-sent")
        mine.locator(".chip-file button").first.click()
        expect(page.locator(".tab.front")).to_contain_text("note 0.txt")
        self.back()

    def back(self):
        """Closes the file in front, and goes to the conversation."""
        self.press("Control+w")
        self.page.locator(".group.main .tab").first.locator(".tab-main").click()
        expect(self.flow).to_be_visible()

    def up_to(self, line):
        """Goes up until a line is there, since only those around the screen are."""
        self.flow.hover()
        for _ in range(40):
            if line.count():
                break
            self.page.mouse.wheel(0, -250)
            self.page.wait_for_timeout(60)
        line.scroll_into_view_if_needed()
        return line

    def shows(self):
        """What the agent has seen and made, and a text with all that a text can have."""
        page, t = self.page, self.t
        self.send("show")
        expect(self.lines.last).to_contain_text("what came of it")
        self.idle()
        # Formulas are drawn, and money is money.
        said = self.lines.last
        expect(said.locator(".tex .katex")).to_have_count(5)
        expect(said.locator(".tex.wide")).to_have_count(2)
        expect(said).to_contain_text("for $5 to $10.")
        expect(said.locator(".tex.as-text")).to_have_count(0)
        # Code in its colours, an alert, a line that breaks in a cell.
        expect(said.locator(".cli-code .tok-keyword").first).to_have_text("export")
        assert said.locator(".cli-code").inner_text().strip() == "export const total = (a: number) => a * 2;"
        expect(said.get_by_role("note")).to_contain_text("The numbers are made up.")
        expect(said).not_to_contain_text("[!NOTE]")
        expect(said.locator("td br")).to_have_count(1)
        # Files that are there: the picture in its place, one line for a table, and a link. One that is not there is a word.
        chart = said.locator("p .shot img")
        assert self.drawn(chart) == [640, 360]
        expect(said.locator(".chip-file")).to_have_count(1)
        expect(said.locator(".chip-file")).to_contain_text("report.csv")
        expect(said.locator(".cli-file")).to_have_text(["out/report.csv", "the notes"])
        page.wait_for_timeout(300)
        assert self.at_end()
        self.look("shows")
        chart.scroll_into_view_if_needed()
        self.look("shows-files")
        # Copied as it was written.
        page.context.grant_permissions(["clipboard-read", "clipboard-write"])
        said.hover()
        said.locator(".cli-row > div > .cli-copy").click()
        text = page.evaluate("navigator.clipboard.readText()")
        assert text.startswith("Here is **what came of it**") and "\\frac{\\sqrt{\\pi}}{2}" in text, text[:80]
        said.locator(".cli-block").hover()
        said.locator(".cli-block .cli-copy").click()
        assert page.evaluate("navigator.clipboard.readText()").strip() == "export const total = (a: number) => a * 2;"
        # Pictures that tools gave to it, further up.
        shot = self.up_to(self.tool("browser"))
        assert self.drawn(shot.locator(".shot img")) == [300, 500]
        shot.locator("button.cli-head").click()
        expect(shot).to_contain_text("The page")
        expect(shot).not_to_contain_text("[image]")
        shot.locator("button.cli-head").click()
        read = self.up_to(self.tool("Read"))
        assert self.drawn(read.locator(".shot img")) == [640, 360]
        self.look("shows-tools")
        self.flow.focus()
        self.press("End")
        # A click opens it like any other file.
        front = page.locator(".tab.front")
        chart.click()
        expect(front).to_contain_text("chart.png")
        self.back()
        self.lines.last.locator(".cli-file", has_text="the notes").click()
        expect(front).to_contain_text("notes.md")
        expect(page.locator(".cm-content")).to_be_visible()  # a line was named, so it is the source
        self.back()
        self.up_to(self.tool("Read")).hover()
        self.tool("Read").get_by_role("button", name=t("Open out/chart.png", "out/chart.png 열기")).click()
        expect(front).to_contain_text("chart.png")
        self.back()
        # Up from the end there is a way back.
        self.send("long 9")
        self.idle()
        end = page.get_by_role("button", name=t("To the end", "맨 아래로"), exact=True)
        expect(end).to_have_count(0)
        self.flow.hover()
        page.mouse.wheel(0, -900)
        expect(end).to_be_visible()
        self.look("up")
        end.click()
        expect(end).to_have_count(0)
        assert self.at_end()

    def names(self):
        """Files named with an @, and what was sent before."""
        page, t = self.page, self.t
        rows = page.locator(".cli-list .row")
        for name in ("src/refund form.ts", "src/refund.ts"):
            (self.world.repo / name).parent.mkdir(exist_ok=True)
            (self.world.repo / name).write_text("export {};\n", encoding="utf-8")
        self.line.focus()
        self.line.press_sequentially("see @refund", delay=20)
        expect(rows).to_have_count(2)
        self.look("names")
        rows.filter(has_text="refund.ts").first.click()
        expect(self.line).to_have_value("see @src/refund.ts ")
        expect(self.line).to_be_focused()
        expect(rows).to_have_count(0)
        self.line.press_sequentially("and @form", delay=20)
        expect(rows).to_have_count(1)
        self.press("Tab")
        expect(self.line).to_have_value('see @src/refund.ts and @"src/refund form.ts" ')
        self.press("Enter")
        expect(self.lines.last).to_contain_text("You said:")
        self.idle()
        # In the middle of a text the name is whole as well, and Enter sends.
        self.line.fill("look @refund.t here")
        self.line.evaluate("e => e.setSelectionRange(14, 14)")
        self.press("Backspace", "t")
        expect(rows).to_have_count(1)
        self.press("Enter")
        expect(self.line).to_have_value("look @src/refund.ts here")
        expect(rows).to_have_count(0)
        self.press("Enter")
        expect(self.lines.last).to_contain_text("look @src/refund.ts here")
        self.idle()
        self.greet("hello again")
        # Up goes through what was sent, and down to where nothing was.
        self.press("ArrowUp")
        expect(self.line).to_have_value("hello again")
        self.press("ArrowUp", "ArrowUp")
        expect(self.line).to_have_value('see @src/refund.ts and @"src/refund form.ts"')
        expect(rows).to_have_count(0)
        self.press("ArrowDown", "ArrowDown", "ArrowDown")
        expect(self.line).to_have_value("")
        # Not from a text of one's own.
        self.line.fill("mine")
        self.press("ArrowUp")
        expect(self.line).to_have_value("mine")
        self.line.fill("")

    # ---- A long one

    def history(self):
        page, t = self.page, self.t
        self.send("history 1000")
        expect(self.lines.last).to_contain_text("That was long ago.", timeout=60000)  # a busy computer takes long to write it
        assert self.at_end()
        assert self.lines.count() < 90, self.lines.count()
        # Up to the top, reading as it goes. What is on the screen stays where it is.
        self.flow.hover()
        for _ in range(400):
            page.mouse.wheel(0, -2500)
            page.wait_for_timeout(25)
            if self.lines.filter(has_text="history 1000").count():
                break
        assert self.lines.count() < 120, self.lines.count()
        expect(self.lines.filter(has_text=re.compile("Question 1$"))).to_have_count(1)
        self.line.fill("slow 60")
        self.line.press("Enter")
        # Sending goes to the end. From there up again, while it writes.
        self.seen("This is line 5 ")
        assert self.at_end()
        self.flow.hover()
        page.mouse.wheel(0, -700)
        page.wait_for_timeout(300)
        first = page.evaluate("""() => { const box = document.querySelector(".cli-flow"), top = box.getBoundingClientRect().top;
          const line = [...box.querySelectorAll(".cli-line")].find((e) => e.getBoundingClientRect().top >= top); window.kept = line; return line.getBoundingClientRect().top; }""")
        moved = page.evaluate("""async (first) => { let most = 0; const until = performance.now() + 2500;
          while (performance.now() < until) { await new Promise(requestAnimationFrame); most = Math.max(most, Math.abs(window.kept.getBoundingClientRect().top - first)); } return most; }""", first)
        assert moved < 1.5, f"what is read moved by {moved}"
        assert not self.at_end()
        self.flow.focus()
        self.press("End")
        page.wait_for_timeout(200)
        assert self.at_end()
        self.line.focus()
        self.press("Escape")
        self.idle()
        # A command folds when it is done, but not while the user is further up and may be reading it.
        for reads in (False, True):
            self.send("run 16")
            self.seen("part 5")
            if reads:
                self.flow.hover()
                page.mouse.wheel(0, -120)
            expect(self.lines.last).to_contain_text("It is made.")
            expect(self.tool("Bash").locator("button.cli-head")).to_have_attribute("aria-expanded", "true" if reads else "false")
        self.idle()

    # ---- More than one

    def begins(self):
        """A session that starts with a request and files, of which nobody sees a terminal."""
        page, t = self.page, self.t
        png = base64.b64encode(PNG).decode()
        carried, tabs = page.locator(".carried"), page.locator(".group.main .tab")
        there = lambda name: expect(carried.filter(has_text=name).get_by_role("status")).to_have_count(0)
        page.locator(".project-head").hover()
        page.get_by_role("button", name=t("New task in shop", "shop 새 작업")).click()
        page.get_by_role("button", name=t("Open", "열기"), exact=True).click()
        request = page.get_by_label(t("Request", "작업 요청"), exact=True)
        expect(request).to_be_focused()
        greeting = page.locator(".greeting")
        expect(greeting.get_by_role("heading")).to_have_text(t("What shall we work on?", "무슨 일을 시작해 볼까요?"))
        expect(greeting.locator(".logo")).to_be_visible()
        self.look("begin")
        # Pasted, dropped and chosen. One is left out, and is gone from the device.
        self.hand("paste", ["first shot.png", "image/png", png])
        there("first shot.png")
        assert self.drawn(carried.locator("img")) == [3, 2]
        self.hand("hold", ["a.txt", "text/plain", 5], at=".greeting")
        expect(page.locator(".cli-drop")).to_be_visible()
        self.hand("drop", ["note.txt", "text/plain", 5], ["not this.txt", "text/plain", 5], at=".greeting")
        with page.expect_file_chooser() as chooser:
            page.locator(".quick-task").get_by_role("button", name=t("Attach files", "파일 첨부")).click()
        chooser.value.set_files([{"name": "report.pdf", "mimeType": "application/pdf", "buffer": b"%PDF-1.4"}])
        expect(carried).to_have_count(4)
        for name in ("note.txt", "not this.txt", "report.pdf"):
            there(name)
        waiting = self.world.root / "config/sent/new"
        assert len(list(waiting.iterdir())) == 4
        carried.filter(has_text="not this.txt").get_by_role("button", name=t("Leave out not this.txt", "not this.txt 빼기")).click()
        expect(carried).to_have_count(3)
        # A terminal takes none of them, and says so.
        page.locator(".say-foot .chip").click()
        options = page.locator(".popover")
        options.get_by_role("radio", name=t("Terminal", "터미널"), exact=True).click()
        expect(page.locator(".say button[type=submit]")).to_be_disabled()
        options.get_by_role("radio", name="Claude Code", exact=True).click()
        for name in ("Opus 5.6", "Opus 5.5", "Opus 4.8", "Opus 4.7"):
            expect(options.get_by_role("radio", name=name, exact=True)).to_have_count(1)
        options.get_by_role("radio", name="Opus 5.5", exact=True).click()
        self.look("begin-files")
        self.press("Escape")
        request.fill("look at this")
        # From here on every picture is looked at for a terminal that is not covered.
        page.evaluate("""() => { window.bare = 0; const look = () => {
          for (const term of document.querySelectorAll(".group.main .term")) if (!term.closest(".body").querySelector(".cover")) window.bare++;
          window.looks = requestAnimationFrame(look); }; look(); }""")
        request.press("Enter")
        expect(tabs).to_have_count(2)
        expect(self.lines.last).to_contain_text("You said:")
        self.idle()
        assert page.evaluate("cancelAnimationFrame(window.looks), window.bare") == 0, "a terminal was to be seen"
        mine = self.lines.filter(has=page.locator(".cli-me")).filter(has_text="look at this").last
        expect(mine.locator(".chip-file")).to_have_text([re.compile("^first shot.png"), re.compile("^note.txt"), re.compile("^report.pdf")])
        expect(mine).not_to_contain_text("@")
        assert not list(waiting.iterdir()), "files are left behind"
        session = self.world.call(page, "session.list")["sessions"][-1]
        assert session["command"][:3] == ["claude", "--model", "claude-opus-5-5"], session
        assert len(list((waiting.parent / session["id"]).iterdir())) == 3
        self.look("begun")
        # One without a word is greeted as well, and can be given another version.
        page.locator(".project-head").hover()
        page.get_by_role("button", name=t("New task in shop", "shop 새 작업")).click()
        page.get_by_role("button", name=t("Open", "열기"), exact=True).click()
        request.press("Enter")
        expect(tabs).to_have_count(3)
        expect(self.line).to_be_visible()
        expect(page.locator(".cli-fresh")).to_be_visible()
        self.look("fresh")
        self.greet("good day")
        expect(page.locator(".cli-fresh")).to_have_count(0)
        model, menu = page.locator(".cli-status button.cut"), page.locator(".menu")
        self.pick(model, "Sonnet")
        model.click()
        menu.get_by_role("menuitemradio", name=t("Other versions…", "다른 버전…")).click()
        expect(menu).to_contain_text(t("New sessions will start with it too", "새 세션의 기본 모델도 바뀝니다"))
        self.look("versions")
        menu.get_by_role("menuitemradio", name="Opus 5.5", exact=True).click()
        expect(model).to_contain_text("Opus 5.5")
        model.click()
        expect(menu.get_by_role("menuitemradio", name=t("Other versions…", "다른 버전…"))).to_have_attribute("aria-checked", "true")
        self.press("Escape")
        (self.world.root / "claude-home/default-model").unlink()
        # One that asks something first stays covered, and gets no key from who types meanwhile. The terminal is a button away.
        self.world.call(page, "session.create", cwd=str(self.world.repo), cols=100, rows=30, command=["claude"], env={"WORKY_STANDIN_TRUST": "Use this server?"})
        expect(tabs).to_have_count(4)
        tabs.last.click()
        cover = page.locator(".greeting.cover")
        expect(cover).to_contain_text(t("Claude Code is starting…", "Claude Code 시작하는 중…"))
        expect(page.locator(".xterm-screen")).to_have_count(1)
        assert not page.evaluate("!!document.activeElement.closest('.term')"), "the covered terminal has the keys"
        self.press("2")
        show = cover.get_by_role("button", name=t("Show the terminal", "터미널로 보기"))
        expect(show).to_be_visible()
        shot(page, "agent-covered-" + t("en", "ko"))  # the terminal under it is not laid out by the app
        show.click()
        expect(cover).to_have_count(0)
        expect(page.locator(".xterm-helper-textarea")).to_be_focused()
        self.press("2")
        expect(self.line).to_be_visible()
        expect(page.locator(".xterm-screen")).to_have_count(0)
        # Whether to trust the folder is asked here, and no terminal is to be seen for it.
        page.evaluate("""() => { window.bare = 0; const look = () => {
          for (const term of document.querySelectorAll(".group.main .term")) if (!term.closest(".body").querySelector(".cover")) window.bare++;
          window.looks = requestAnimationFrame(look); }; look(); }""")
        self.world.call(page, "session.create", cwd=str(self.world.repo), cols=100, rows=30, command=["claude"], env={"WORKY_STANDIN_TRUST": "1"})
        expect(tabs).to_have_count(5)
        tabs.last.click()
        expect(self.ask).to_contain_text(t("May the agent start in this folder?", "이 폴더에서 에이전트를 시작할까요?"))
        expect(self.ask).to_contain_text(str(self.world.repo))
        expect(self.picks).to_have_count(2)
        self.look("trust")
        page.wait_for_timeout(700)
        self.press("1")
        expect(self.ask).to_have_count(0)
        expect(self.button("Send", "보내기")).to_be_enabled()
        assert page.evaluate("cancelAnimationFrame(window.looks), window.bare") == 0, "a terminal was to be seen"
        for left in (4, 3, 2, 1):
            self.press("Control+w")
            page.locator(".dialog .btn").last.click()
            expect(tabs).to_have_count(left)

    def several(self):
        """More agents on one branch. Each has a line in the sidebar."""
        page, t = self.page, self.t
        page.set_viewport_size({"width": 1400, "height": 800})
        rows, tabs = page.locator(".side .task"), page.locator(".group.main .tab")
        expect(rows).to_have_count(1)
        self.world.trust(self.world.repo)
        page.locator(".project-head").hover()
        page.get_by_role("button", name=t("New task in shop", "shop 새 작업")).click()
        branch = page.get_by_role("combobox", name=t("Branch", "브랜치"))
        expect(branch).to_have_value("main")
        expect(branch).to_be_focused()
        page.locator(".chips .chip", has_text=re.compile("Claude|Codex")).first.click()
        page.locator(".popover").get_by_role("radio", name="Codex CLI", exact=True).click()
        self.press("Escape")
        page.get_by_role("button", name=t("Open", "열기"), exact=True).click()
        request = page.get_by_label(t("Request", "작업 요청"), exact=True)
        expect(request).to_be_focused()
        request.press("Enter")
        expect(tabs).to_have_count(2)
        expect(rows).to_have_count(2)
        expect(rows.nth(1)).to_contain_text("Codex")
        for i in (0, 1):
            rows.nth(i).click()
            expect(rows.nth(i)).to_have_attribute("aria-current", "page")
            expect(page.locator(".side .task[aria-current]")).to_have_count(1)
            expect(tabs.nth(i)).to_have_class(re.compile("front"))
        # A name is the agent's own then, and a file in front is nobody's.
        rows.nth(1).click(button="right")
        page.get_by_role("menuitem", name=t("Rename", "이름 바꾸기")).click()
        name = page.locator(".side .task.editing input")
        name.fill("Reviewer")
        name.press("Enter")
        expect(rows.nth(1)).to_contain_text("Reviewer")
        expect(tabs.nth(1)).to_contain_text("Reviewer")
        page.locator(".node", has_text="README.md").click()
        expect(page.locator(".md-body")).to_be_visible()
        expect(rows.nth(1)).to_have_attribute("aria-current", "page")
        self.look("several")
        tabs.filter(has_text="README.md").locator(".tab-main").click()
        self.press("Control+w")
        rows.nth(1).click()
        self.press("Control+w")
        page.locator(".dialog .btn").last.click()
        expect(rows).to_have_count(1)

    def drags(self):
        """Tabs and files dragged onto what is open."""
        page, t = self.page, self.t
        page.set_viewport_size({"width": 1500, "height": 800})
        for name in ("guide.md", "notes.md"):
            (self.world.repo / name).write_text("# " + name + "\n\n" + "words " * 300, encoding="utf-8")
        zones, zone, side = page.locator(".drop-zones"), page.locator(".drop-zone"), page.locator(".group.side")
        node = lambda name: page.locator(".node", has_text=name)
        tab = lambda name: page.locator(".tab", has_text=name)
        # What was dropped can take a moment to be there on a busy computer.
        has = lambda group, *names: expect(page.locator(f".group.{group} .tab .cut")).to_have_text(list(names))
        last = lambda group, name: expect(page.locator(f".group.{group} .tab .cut").last).to_have_text(name)
        expect(node("notes.md")).to_be_visible()

        def at(what, across=0.5, down=0.5):
            box = what.bounding_box()
            return box["x"] + box["width"] * across, box["y"] + box["height"] * down

        def drag(what, to, drop=True, slot=None):
            """Returns where the mark was. The browser of a test tells of a drag only while the pointer moves."""
            x, y = at(what)
            page.mouse.move(x, y)
            page.mouse.down()
            page.mouse.move(x + 6, y + 6, steps=3)
            page.wait_for_timeout(60)
            page.mouse.move(*to, steps=6)
            page.mouse.move(to[0] + 1, to[1])
            page.wait_for_timeout(80)
            shown = zone.bounding_box() if zone.count() else None
            if slot:
                expect(page.locator(".slot-" + slot)).to_have_count(1)
            if not drop:
                self.press("Escape")
            page.mouse.up()
            expect(zones).to_have_count(0)
            return shown

        bench, sheet = page.locator(".workbench"), lambda group: page.locator(f".group.{group} .sheet")

        def same(shown, sheet, keys=("x", "width")):
            """Waits until what was dropped is where the mark was."""
            for _ in range(40):
                box = sheet.bounding_box()
                if shown and box and all(abs(shown[k] - box[k]) < 2 for k in keys):
                    return True
                page.wait_for_timeout(50)
            raise AssertionError((shown, sheet.bounding_box()))
        assert drag(page.locator(".tab").first, at(bench, 0.8)) is None, "the only tab has nowhere to go"
        shown = drag(node("guide.md"), at(bench, 0.85))
        expect(side.locator(".md-body h1")).to_have_text("guide.md")
        assert same(shown, sheet("side")), shown
        drag(node("notes.md"), at(bench, 0.85), drop=False)
        has("side", "guide.md")
        drag(node("notes.md"), at(tab("guide.md"), 0.4), slot="before")
        has("side", "notes.md", "guide.md")
        assert same(drag(tab("notes.md"), at(bench, 0.3)), sheet("main"))
        has("side", "guide.md")
        last("main", "notes.md")
        page.get_by_role("button", name=t("One group again", "분할 합치기")).click()
        expect(side).to_have_count(0)
        shown = drag(tab("guide.md"), at(bench, 0.2))
        has("main", "guide.md")
        assert same(shown, sheet("main")), shown
        page.get_by_role("button", name=t("One group again", "분할 합치기")).click()
        # Below, and then on the right of that: up to four. A group below has its tabs over it.
        merge = page.get_by_role("button", name=t("One group again", "분할 합치기"))
        panes = lambda *names: expect(page.locator(".workbench .group")).to_have_count(len(names)) or [expect(page.locator(f".group.{n}")).to_have_count(1) for n in names]
        shown = drag(tab("guide.md"), at(bench, 0.5, 0.9))
        panes("main", "mainLow")
        has("mainLow", "guide.md")
        assert same(shown, page.locator(".group.mainLow"), ("x", "width", "y"))
        shown = drag(tab("notes.md"), at(bench, 0.95, 0.4))
        panes("main", "mainLow", "side")
        assert same(shown, sheet("side"), ("x", "width", "y", "height"))
        shown = drag(node("README.md"), at(sheet("side"), 0.5, 0.9))
        panes("main", "mainLow", "side", "sideLow")
        assert same(shown, page.locator(".group.sideLow"), ("x", "width", "y"))
        page.locator(".group.mainLow .sheet").click()
        expect(tab("guide.md")).to_have_class(re.compile("front"))
        self.look("four")
        # In the middle of one it joins that one, and among the tabs of one below as well.
        drag(tab("README.md"), at(sheet("mainLow"), 0.5, 0.5))
        panes("main", "mainLow", "side")
        has("mainLow", "guide.md", "README.md")
        drag(tab("README.md"), at(tab("guide.md"), 0.2), slot="before")
        has("mainLow", "README.md", "guide.md")
        # The line between two is moved like any other.
        line = page.get_by_role("separator", name=t("Height of the group at the top left", "왼쪽 위 그룹 높이"))
        before = page.locator(".group.main").bounding_box()["height"]
        line.focus()
        self.press("ArrowDown", "ArrowDown")
        page.wait_for_function("least => document.querySelector('.group.main').getBoundingClientRect().height > least", arg=before + 20)
        # It is there again after a restart, and in a low window shown as one.
        page.reload()
        panes("main", "mainLow", "side")
        has("mainLow", "README.md", "guide.md")
        page.set_viewport_size({"width": 1500, "height": 480})
        panes("main", "side")
        page.set_viewport_size({"width": 1500, "height": 800})
        panes("main", "mainLow", "side")
        # With the menu as well. The last tab of a group takes the group with it.
        tab("guide.md").click(button="right")
        page.get_by_role("menuitem", name=t("Move up", "위로 옮기기"), exact=True).click()
        has("mainLow", "README.md")
        tab("guide.md").click(button="right")
        page.get_by_role("menuitem", name=t("Split below", "아래로 분할"), exact=True).click()
        has("mainLow", "README.md", "guide.md")
        for name in ("guide.md", "README.md"):
            tab(name).locator(".tab-main").click()
            self.press("Control+w")
            expect(tab(name)).to_have_count(0)
        panes("main", "side")
        merge.click()
        panes("main")
        # Too narrow for two, so what is dropped comes to the front.
        page.set_viewport_size({"width": 1060, "height": 800})
        page.wait_for_timeout(200)
        assert bench.bounding_box()["width"] < 640, bench.bounding_box()
        assert same(drag(node("README.md"), at(bench, 0.85)), sheet("main"))
        expect(page.locator(".tab.front")).to_contain_text("README.md")
        expect(side).to_have_count(0)

    def menus(self):
        """What a right click offers for tasks and projects."""
        page, t, world = self.page, self.t, self.world
        page.set_viewport_size({"width": 1280, "height": 800})
        page.context.grant_permissions(["clipboard-read", "clipboard-write"])
        zoo = world.root / "zoo"
        zoo.mkdir()
        for args in (("init", "-q", "-b", "main"), ("commit", "-q", "--allow-empty", "-m", "Start")):
            subprocess.run(["git", "-C", zoo, *args], env=world.env, check=True)
        shop = next(p["id"] for p in world.call(page, "project.list")["projects"] if p["name"] == "shop")
        paths = {name: world.call(page, "worktree.create", projectId=shop, branch=name)["worktree"]["path"] for name in ("feat/one", "feat/two")}
        world.call(page, "project.add", path=str(zoo))
        rows, folds, menu = page.locator(".side .task:not(.others)"), page.locator(".project-fold"), page.locator(".menu")
        away = lambda en, ko: page.get_by_role("button", name=t(en, ko), exact=True)
        task, project = lambda name: rows.filter(has_text=name), lambda name: page.locator(".project-head", has_text=name)

        def pick(what, en, ko):
            what.click(button="right")
            menu.get_by_role("menuitem", name=t(en, ko), exact=True).click()
            expect(menu).to_have_count(0)

        def copied(text):
            assert page.evaluate("navigator.clipboard.readText()") == text

        expect(rows).to_have_count(4)
        expect(folds).to_have_text(["shop", "zoo"])
        pick(task("feat/two"), "Copy branch name", "브랜치 이름 복사")
        copied("feat/two")
        pick(task("feat/two"), "Copy path", "경로 복사")
        copied(paths["feat/two"])
        pick(project("zoo"), "Copy path", "경로 복사")
        assert Path(page.evaluate("navigator.clipboard.readText()")) == zoo
        # On top until it is let go, also after a restart.
        pick(task("feat/two"), "Pin to top", "상단에 고정")
        expect(rows.first).to_contain_text("feat/two")
        pick(project("zoo"), "Pin to top", "상단에 고정")
        expect(folds).to_have_text(["zoo", "shop"])
        # What is put away leaves the screen, and only the list.
        task("feat/one").click()
        pick(task("feat/one"), "Archive", "보관")
        expect(rows).to_have_count(3)
        expect(page.locator(".home")).to_be_visible()
        page.reload()
        expect(rows).to_have_count(3)
        expect(folds).to_have_text(["zoo", "shop"])
        expect(rows.nth(1)).to_contain_text("feat/two")
        away("1 archived task", "보관한 작업 1개").click()
        expect(task("feat/one")).to_have_count(1)
        # It is back as soon as an agent works there, and cannot be put away then.
        id = world.session(page, "claude", paths["feat/one"])
        world.call(page, "agent.send", sessionId=id, id="message-away", text="slow 60", files=[])
        expect(away("1 archived task", "보관한 작업 1개")).to_have_count(0)
        task("feat/one").click(button="right")
        expect(menu.get_by_role("menuitem", name=t("Archive", "보관"), exact=True)).to_be_disabled()
        self.press("Escape")
        world.call(page, "session.close", sessionId=id)
        # A project with all it has. A new task there brings it back.
        pick(project("zoo"), "Archive", "보관")
        expect(folds).to_have_text(["shop"])
        fold = away("1 archived project", "보관한 프로젝트 1개")
        fold.click()
        expect(folds).to_have_count(2)
        project("zoo").hover()
        page.get_by_role("button", name=t("New task in zoo", "zoo 새 작업")).click()
        page.get_by_role("button", name=t("Open", "열기"), exact=True).click()
        expect(fold).to_have_count(0)
        expect(folds).to_have_text(["zoo", "shop"])
        pick(project("zoo"), "Unpin", "고정 해제")
        expect(folds).to_have_text(["shop", "zoo"])

    # ---- Codex, where that is different

    def codex(self):
        page, t = self.page, self.t
        # It asks before it starts, and nothing can be sent until then.
        expect(self.ask).to_contain_text(t("May the agent start in this folder?", "이 폴더에서 에이전트를 시작할까요?"))
        expect(self.picks).to_have_count(3)
        expect(page.locator(".cli-type")).to_have_class(re.compile("away"))
        self.look("codex-trust")
        # The third one ends the session. Escape must not come near it.
        page.wait_for_timeout(700)
        self.press("Escape")
        expect(self.picks).to_have_count(3)
        self.press("1")
        expect(self.ask).to_have_count(0)
        # It has something to ask itself, which only the terminal shows. The view says so.
        notice = page.get_by_role("alert").filter(has_text=t("is not ready", "준비되지 않았습니다"))
        expect(notice).to_be_visible()
        expect(self.button("Send", "보내기")).to_be_disabled()
        self.look("codex-not-ready")
        notice.get_by_role("button", name=t("Show the terminal", "터미널로 보기")).click()
        expect(page.locator(".xterm-screen")).to_be_visible()
        page.locator(".xterm-helper-textarea").focus()
        page.wait_for_timeout(300)
        self.press("3")
        page.wait_for_timeout(500)
        self.button("Show the terminal", "터미널로 보기").click()
        expect(notice).to_have_count(0)
        # Codex starts only now, and takes nothing before that.
        expect(self.button("Send", "보내기")).to_be_enabled()
        # Files as well, although it took none when the view was opened.
        self.line.focus()
        self.hand("paste", ["shot.png", "image/png", base64.b64encode(PNG).decode()])
        carried = page.locator(".carried")
        expect(carried.get_by_role("status")).to_have_count(0)
        expect(carried).to_have_count(1)
        carried.get_by_role("button", name=t("Leave out shot.png", "shot.png 빼기")).click()
        self.send("work")
        expect(self.lines.last).to_contain_text("Refunds take an amount and a reason now.")
        self.idle()
        expect(self.lines.filter(has_text="Looking at refunds")).not_to_contain_text("**")
        status = page.locator(".cli-status")
        expect(status).to_contain_text("%")
        self.look("codex-work")
        mode, model = status.locator("button.mode"), status.locator("button.cut")
        for name in (t("Plan mode", "계획 모드"), t("Read Only", "읽기 전용"), t("Default", "기본 권한")):
            self.pick(mode, name)
        self.pick(model, "GPT-6.3 Astra")
        self.pick(model, "high")
        expect(model).to_have_text("GPT-6.3 Astra · high")
        # Its conversation can be made shorter, and not be begun anew, from here.
        status.locator("button.num").click()
        panel = page.get_by_role("dialog", name=t("Context", "컨텍스트"))
        expect(panel.locator("header .num")).to_contain_text(" / ")
        expect(panel.get_by_role("button")).to_have_count(1)
        self.look("codex-context")
        self.press("Escape")
        # One step changes two files.
        self.send("edit")
        expect(self.ask).to_contain_text("reasons.ts")
        self.look("codex-edit")
        page.wait_for_timeout(700)
        self.press("1")
        expect(self.lines.last).to_contain_text("Done.")
        self.tool("Edit").locator("button.cli-head").click()
        expect(self.tool("Edit").get_by_text("export const reasons = [];")).to_be_visible()
        self.idle()
        # An ask that nobody waits for leaves the input alone.
        self.send("async")
        expect(self.ask).to_contain_text("Which color?")
        expect(self.lines.last).to_contain_text("I asked and go on.")
        expect(self.line).to_be_focused()
        self.look("codex-optional")
        self.idle()
        # It outlives the turn, and is there as well when the conversation is opened again.
        page.reload()
        expect(self.ask).to_contain_text("Which color?")
        page.wait_for_timeout(700)
        self.picks.filter(has_text="Blue").click()
        expect(self.ask).to_contain_text("Any other wish?")
        # This one has nothing to choose from, only an answer of one's own.
        self.press("Enter")
        self.ask.locator("textarea").fill("No")
        self.press("Enter")
        expect(self.ask.get_by_role("button", name=t("Send", "보내기"), exact=True)).to_be_focused()
        self.press("Enter")
        expect(self.ask).to_have_count(0)
        self.idle()
        # An ask is in the terminal as well. Answered there, it goes from here.
        other = page.context.new_page()
        other.goto(self.world.daemon.url(self.world.origin))
        other.locator(".side .task").first.click()
        other.get_by_role("button", name=t("Show the terminal", "터미널로 보기"), exact=True).click()
        expect(other.locator(".xterm-screen")).to_be_visible()
        page.bring_to_front()
        self.line.fill("ask")
        self.press("Enter")
        self.press(*"next")
        expect(self.ask).to_contain_text("pnpm test auth")
        other.bring_to_front()
        other.locator(".xterm-helper-textarea").focus()
        other.wait_for_timeout(500)
        other.keyboard.press("Enter")
        page.bring_to_front()
        expect(self.ask).to_have_count(0)
        expect(self.lines.last).to_contain_text("Done.")
        expect(self.line).to_have_value("next")
        other.close()


PARTS = ("works", "fails", "asks", "questions", "agents", "background", "queue", "commands", "settings", "terminal", "files", "shows", "names", "begins", "several", "drags", "menus")


def go_through(language, size, agent, parts):
    with tempfile.TemporaryDirectory(prefix="worky-agent-", ignore_cleanup_errors=True) as tmp, frontend() as origin, sync_playwright() as pw:
        world = World(Path(tmp).resolve(), origin)
        browser = pw.chromium.launch(executable_path=os.environ.get("WORKY_BROWSER"))
        errors = []
        try:
            page = browser.new_context(locale=language, reduced_motion="reduce", viewport=dict(zip(("width", "height"), size))).new_page()
            page.set_default_timeout(15000)
            page.on("pageerror", lambda e: errors.append(e.stack))
            # A page of the same address that is not the app, which would look for a daemon.
            page.goto(origin + "/nothing-here")
            if agent == "codex":
                (world.root / "codex-home/standin.json").write_text(json.dumps({"hooks": True}), encoding="utf-8")
            world.call(page, "project.add", path=str(world.repo))
            world.session(page, agent)
            page.goto(world.daemon.url(origin))
            page.locator(".side .task").first.click()
            tour = Tour(page, world, language)
            try:
                for part in parts:
                    getattr(tour, part)()
                    print(language, part, "passed", flush=True)
                assert not errors, errors
            except Exception:
                shot(page, "agent-failure")
                print("Page errors:", errors)
                raise
        finally:
            browser.close()
            world.close()


def main():
    expect.set_options(timeout=15000)
    asked = sys.argv[1:] or [*PARTS, "history", "codex"]
    has_codex = (SOURCE / "internal/codextest/codex").is_dir()
    only = os.environ.get("WORKY_TEST_LANGUAGE")
    for language, size in (("ko", (1280, 800)), ("en", (900, 620))):
        if only and language != only:
            continue
        if parts := [part for part in PARTS if part in asked]:
            go_through(language, size, "claude", parts)
        # In a conversation of its own, so that it begins at the top.
        if "history" in asked:
            go_through(language, size, "claude", ["history"])
        if "codex" in asked and has_codex:
            go_through(language, size, "codex", ["codex"])
    if "codex" in asked and not has_codex:
        print("codex skipped: this daemon has no source for the conversations of Codex")
    print("agent: ok")


if __name__ == "__main__":
    main()
