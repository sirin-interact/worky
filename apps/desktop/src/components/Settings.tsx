import { useState } from "preact/hooks";

import { LAUNCHERS, shellName } from "../lib/agents.ts";
import { offered } from "../lib/launch.ts";
import { projectAccounts } from "../lib/accountActions.ts";
import { LANGS, lang, many, setLang, t } from "../lib/i18n.ts";
import { forgetProject } from "../lib/operations.ts";
import { tilde } from "../lib/paths.ts";
import { closeSettings, configure, defaults, openSettings, overrides, prefs, settings, type SettingsPage } from "../lib/preferences.ts";
import { ask, dialog, hosts, projects, rightOpen, rightView, say, theme, THEMES } from "../lib/store.ts";
import { leftOpen, leftRows, leftWidth, nativeWindow, outlineHeight, outlineOpen, rightRows, rightWidth, splitRatio, terminalHeight } from "../lib/ui.ts";
import { askForRelease, canUpdate, newerDaemon, release } from "../lib/updates.ts";
import { classes } from "../lib/util.ts";
import { version } from "../../package.json";
import { ProjectAccount } from "./Accounts.tsx";
import { revealProject } from "./AddProject.tsx";
import { AgentSettings, CommandField } from "./AgentSettings.tsx";
import { Devices } from "./Devices.tsx";
import { hostName } from "./Form.tsx";
import { Icon, type IconName } from "./Icons.tsx";
import { named, renaming } from "./Rename.tsx";
import { nameOf, ProjectName } from "./Sidebar.tsx";
import { Choice, Copy, Pick, Row, Section, Step, Toggle, useSettingsHost } from "./SettingControls.tsx";
import { DaemonButton, UpdateButton } from "./Update.tsx";
import license from "../../../../LICENSE?raw";
import fonts from "../fonts/LICENSES.md?raw";

const PAGES: { id: SettingsPage; label: () => string; icon: IconName; color: string }[] = [
  { id: "general", label: () => t("General", "일반"), icon: "sliders-horizontal", color: "lilac" },
  { id: "projects", label: () => t("Projects", "프로젝트"), icon: "folder-git-2", color: "apricot" },
  { id: "editor", label: () => t("Editor", "편집기"), icon: "code-xml", color: "sky" },
  { id: "terminal", label: () => t("Terminal", "터미널"), icon: "square-terminal", color: "muted" },
  { id: "agents", label: () => t("Agents", "에이전트"), icon: "bot", color: "coral" },
  { id: "hosts", label: () => t("Devices", "기기"), icon: "monitor-smartphone", color: "mint" },
  { id: "shortcuts", label: () => t("Shortcuts", "단축키"), icon: "keyboard", color: "muted" },
  { id: "about", label: () => t("About", "정보"), icon: "info", color: "muted" },
];

function resetPanels() {
  leftWidth.value = 284; rightWidth.value = 324; outlineHeight.value = 220;
  terminalHeight.value = 236; splitRatio.value = 0.6; leftRows.value = rightRows.value = 0.5; leftOpen.value = true; rightOpen.value = true;
  outlineOpen.value = true; rightView.value = "files";
}

function General() {
  return <>
    <Section title={t("Language", "언어")}>
      <Row title={t("Display language", "표시 언어")}><Pick label={t("Display language", "표시 언어")} value={lang.value} choices={LANGS.map((l) => [l.id, l.name] as const)} change={setLang} /></Row>
    </Section>
    <Section title={t("Theme", "테마")} bare>
      <div class="themes">{THEMES.map((item) => <button key={item.id} type="button" aria-pressed={item.id === theme.value} onClick={() => (theme.value = item.id)}>
        <span class="theme-look" data-theme={item.id} aria-hidden="true"><span><i /><i /><i /></span><span><i /><i /><i /><i /></span></span>{item.name()}</button>)}</div>
    </Section>
    <Section title={t("Start and display", "시작과 화면")}>
      <Toggle field="restore" title={t("Open the last task again", "마지막 작업 이어서 열기")} />
      {nativeWindow && <Toggle field="rememberWindow" title={t("Remember the window's size and place", "창 크기와 위치 기억")} />}
      <Toggle field="compact" title={t("Compact lists", "간결한 목록")} />
    </Section>
    <Section title={t("Reset", "초기화")}>
      <Row title={t("Panel layout", "패널 배치")}><button type="button" class="btn line s" onClick={() => { resetPanels(); say(t("Layout reset", "패널 배치를 초기화했습니다")); }}>{t("Reset", "초기화")}</button></Row>
      <Row title={t("Display settings", "표시 설정")}><button type="button" class="btn line s" onClick={async () => {
        if (!await ask(t("Reset the display settings?", "표시 설정을 초기화할까요?"), t("Reset", "초기화"), t("The theme, editor and terminal go back to how they were at first. Projects and devices stay.", "테마, 편집기, 터미널 설정이 처음으로 돌아갑니다. 프로젝트와 기기는 그대로입니다."), true)) return;
        theme.value = "ink";
        // How the app starts, what it lists and whether it looks for updates is no look.
        const { restore, rememberWindow, sort, hidden, showUsage, checkUpdates, launcher } = prefs.peek();
        prefs.value = { ...defaults, restore, rememberWindow, sort, hidden, showUsage, checkUpdates, launcher };
        resetPanels();
      }}>{t("Reset", "초기화")}</button></Row>
    </Section>
  </>;
}

function ProjectSettings() {
  const rows = hosts.value.flatMap((host) => (projects.value[host.config.id] ?? []).map((project) => ({ host, project })));
  return <>
    <Section title={t("Projects", "프로젝트")} action={<button type="button" class="btn s" onClick={() => (dialog.value = { kind: "project" })}><Icon name="plus" size={14} />{t("Add project", "프로젝트 추가")}</button>}>
      {!rows.length && <Row title={t("No projects yet", "추가한 프로젝트가 없습니다")} />}
      {rows.map(({ host, project }) => <Row key={host.config.id + project.id} icon={<Icon name="folder-git-2" size={18} color="var(--apricot)" />}
        title={renaming.value === nameOf({ host, project }) ? <ProjectName host={host} project={project} />
          : <button type="button" class="plain" disabled={!host.ready} title={project.path} onClick={() => revealProject(host, project)}>{project.name}</button>}
        detail={[hosts.value.length > 1 && hostName(host), tilde(project.path, host.home, host.os), many(project.worktrees.filter((tree) => !tree.foreign).length, "task", "tasks", "작업 #개"), projectAccounts(host, project)].filter(Boolean).join(" · ")}>
        <ProjectAccount host={host} project={project} />
        <button type="button" class="ib" title={t("Rename", "이름 바꾸기")} aria-label={t(`Rename ${project.name}`, `${project.name} 이름 바꾸기`)} disabled={!host.ready} {...named(nameOf({ host, project }))} onClick={() => (renaming.value = nameOf({ host, project }))}><Icon name="pencil" size={15} /></button>
        <button type="button" class="ib" title={t("Remove from the list", "목록에서 빼기")} aria-label={t(`Remove ${project.name} from the list`, `${project.name} 목록에서 빼기`)} disabled={!host.ready} onClick={() => void forgetProject(host, project)}><Icon name="x" /></button>
      </Row>)}
    </Section>
    <Section title={t("Tasks", "작업")}>
      <Choice field="sort" title={t("Order", "목록 정렬")} choices={[["original", t("As added", "추가한 순서")], ["name", t("Name", "이름")], ["attention", t("Needs input first", "입력 대기 먼저")]]} />
      <Choice field="launcher" title={t("Start new tasks with", "새 작업의 기본 에이전트")} choices={LAUNCHERS.filter((l) => hosts.value.some((h) => offered(h).includes(l))).map((l) => [l.id, l.label] as const)} />
    </Section>
  </>;
}

function EditorSettings() {
  const p = prefs.value;
  const indent = p.showWhitespace ? (p.tabs ? "→".padEnd(p.tabWidth) : "·".repeat(p.tabWidth)) : " ".repeat(p.tabWidth);
  const line = (n: number, code: preact.ComponentChildren) => <div>{p.numbers && <span class="line-number">{n}</span>}{code}</div>;
  return <>
    <Section title={t("Look", "표시")}>
      <div class="sample mono" style={{ fontSize: p.editorSize + "px" }} aria-hidden="true">
        {line(1, <><span class="tok-keyword">function</span> <span class="tok-variableName2">welcome</span>(name) {"{"}</>)}
        {line(2, <><span class="sample-space">{indent}</span><span class="tok-keyword">return</span> <span class="tok-string">"{t("Hello", "안녕하세요")}, "</span> + name;</>)}
        {line(3, "}")}
      </div>
      <Step field="editorSize" title={t("Text size", "글자 크기")} />
      <Toggle field="numbers" title={t("Line numbers", "줄 번호")} />
      <Toggle field="wrap" title={t("Wrap long lines", "긴 줄 자동 줄바꿈")} />
      <Toggle field="showWhitespace" title={t("Show spaces", "공백 문자 표시")} />
    </Section>
    <Section title={t("Typing", "입력")}>
      <Choice field="tabWidth" title={t("Indentation", "들여쓰기 너비")} choices={[[2, "2"], [4, "4"], [8, "8"]]} />
      <Toggle field="tabs" title={t("Indent with tabs", "탭 문자로 들여쓰기")} />
      <Toggle field="autoSave" title={t("Save automatically", "자동 저장")} />
    </Section>
    <Section title={t("Documents", "문서")}>
      <Choice field="markdown" title={t("Open Markdown as", "Markdown을 처음 열 때")} choices={[["preview", t("Preview", "미리보기")], ["source", t("Source", "소스")], ["split", t("Side by side", "나란히 보기")]]} />
    </Section>
  </>;
}

const SHELLS = ["pwsh", "powershell", "cmd", "bash", "zsh", "fish", "nu"];

function TerminalSettings() {
  const [host, chooser] = useSettingsHost();
  const p = prefs.value;
  const chosen = host ? overrides(host.config.id).shell ?? "" : "";
  const shells = SHELLS.filter((s) => host?.info?.programs[s]);
  return <>
    {host && <Section title={t("Shell", "셸")} action={chooser}>
      <Row title={t("New terminals run", "새 터미널에서 실행")}><Pick label={t("Shell", "셸")} value={chosen} change={(value) => configure(host.config.id, "shell", value)}
        choices={[["", t("Default shell", "기본 셸")] as const, ...shells.map((s) => [s, shellName(s)] as const), ...(chosen && !shells.includes(chosen) ? [[chosen, chosen] as const] : [])]} /></Row>
      <Row title={t("Command", "실행 명령")}><CommandField host={host} key={host.config.id} id="shell" label={t("Shell command", "셸 실행 명령")} placeholder={host.info?.shell ?? ""} /></Row>
    </Section>}
    <Section title={t("Look", "표시")}>
      <div class="sample mono" style={{ fontSize: p.terminalSize + "px" }} aria-hidden="true"><span class="sample-space">~/Worky</span> git status<br /><span class="sample-space">~/Worky</span> <i class={"sample-cursor " + p.cursorStyle + (p.cursorBlink ? " blink" : "")} /></div>
      <Step field="terminalSize" title={t("Text size", "글자 크기")} />
      <Choice field="cursorStyle" title={t("Cursor", "커서 모양")} choices={[["block", t("Block", "블록")], ["bar", t("Bar", "세로선")], ["underline", t("Underline", "밑줄")]]} />
      <Toggle field="cursorBlink" title={t("Blinking cursor", "커서 깜빡임")} />
      <Choice field="scrollback" title={t("Lines to keep", "보관할 줄 수")} choices={[1000, 5000, 10000, 30000, 50000].map((n) => [n, n.toLocaleString()] as const)} />
    </Section>
  </>;
}

const SHORTCUTS: { area: () => string; keys: [() => string, string][] }[] = [
  { area: () => t("Tasks", "작업"), keys: [
    [() => t("New task", "새 작업"), "Ctrl Shift N"], [() => t("Add project", "프로젝트 추가"), "Ctrl O"], [() => t("Find a task", "작업 찾기"), "Ctrl K"],
    [() => t("Next task that needs input", "입력을 기다리는 다음 작업"), "Ctrl Shift J"]] },
  { area: () => t("Tabs", "탭"), keys: [
    [() => t("New tab", "새 탭"), "Ctrl T"], [() => t("Close tab", "탭 닫기"), "Ctrl W"], [() => t("Next tab", "다음 탭"), "Ctrl Tab"], [() => t("Previous tab", "이전 탭"), "Ctrl Shift Tab"],
    [() => t("Terminal below", "아래 터미널"), "Ctrl `"], [() => t("New terminal below", "아래에 새 터미널"), "Ctrl Shift `"]] },
  { area: () => t("Files", "파일"), keys: [
    [() => t("Find a file", "파일 찾기"), "Ctrl P"], [() => t("Search in files", "파일 내용 검색"), "Ctrl Shift F"], [() => t("Find in the file", "현재 파일에서 찾기"), "Ctrl F"],
    [() => t("Save", "저장"), "Ctrl S"], [() => t("Save all", "모두 저장"), "Ctrl Shift S"]] },
  { area: () => t("Changes", "변경 사항"), keys: [
    [() => t("Show the changes", "변경 사항 보기"), "Ctrl Shift G"], [() => t("Next changed file", "다음 변경 파일"), "F7"], [() => t("Previous changed file", "이전 변경 파일"), "Shift F7"], [() => t("Commit", "커밋"), "Ctrl Enter"]] },
  { area: () => t("Window", "화면"), keys: [
    [() => t("Sidebar", "사이드바"), "Ctrl B"], [() => t("Right panel", "오른쪽 패널"), "Ctrl Alt B"], [() => t("Settings", "설정"), "Ctrl ,"]] },
];

function Shortcuts() {
  const [query, setQuery] = useState("");
  const plain = (text: string) => text.replaceAll(" ", "").toLowerCase();
  const found = SHORTCUTS.map(({ area, keys }) => ({ area: area(), keys: keys.filter(([label, key]) => plain(area() + label() + key).includes(plain(query))) })).filter((g) => g.keys.length);
  return <>
    <label class="box s"><Icon name="search" size={15} color="var(--dim)" /><input aria-label={t("Find a shortcut", "단축키 찾기")} placeholder={t("Find a shortcut", "단축키 찾기")} value={query} spellcheck={false} onInput={(e) => setQuery(e.currentTarget.value)} /></label>
    {found.map(({ area, keys }) => <Section title={area} key={area}>{keys.map(([label, key]) => <Row title={label()} key={key}><span class="keys">{key.split(" ").map((k) => <kbd key={k}>{k}</kbd>)}</span></Row>)}</Section>)}
    {!found.length && <p class="note">{t("No matching shortcuts", "일치하는 단축키가 없습니다")}</p>}
  </>;
}

function About() {
  const [asking, setAsking] = useState(false);
  const facts = [`Worky ${version}`, ...hosts.value.map((h, i) => (h.config.local ? "local" : "remote-" + i) + " · " + h.state +
    (h.ready ? ` · ${h.os} · workyd ${h.version} · git ${h.info?.programs.git ? "yes" : "unknown"}` : ""))].join("\n");
  const local = hosts.value.find((h) => h.config.local);
  return <>
    <Section title="Worky">
      <Row title={t("App", "앱")}><span class="state-text num">{version}</span>
        {release.value ? <><span class="state-text num">→ {release.value.version}</span><UpdateButton look="btn main s" /></>
          : canUpdate && <button type="button" class="btn line s" disabled={asking} onClick={async () => { setAsking(true); await askForRelease(); setAsking(false); }}>{t("Check for updates", "업데이트 확인")}</button>}</Row>
      {canUpdate && <Toggle field="checkUpdates" title={t("Check for updates automatically", "업데이트 자동 확인")} />}
      {local?.version && <Row title="workyd"><span class="state-text num">{local.version}</span>
        {newerDaemon.value && <><span class="state-text num">→ {newerDaemon.value}</span><DaemonButton /></>}</Row>}
      <Row title={t("Details for a bug report", "문제 신고용 정보")}><Copy label={t("Copy", "복사")} text={facts} /></Row>
    </Section>
    <Section title={t("Licenses", "라이선스")} note="© 2026 SiRin">
      <details class="license"><summary>GNU Affero General Public License 3.0</summary><pre class="mono">{license}</pre></details>
      <details class="license"><summary>{t("Fonts and icons", "글꼴과 아이콘")}</summary><pre class="mono">{fonts}</pre></details>
    </Section>
  </>;
}

const CONTENT: Record<SettingsPage, () => preact.JSX.Element> = {
  general: General, editor: EditorSettings, projects: ProjectSettings, hosts: Devices, agents: AgentSettings,
  terminal: TerminalSettings, shortcuts: Shortcuts, about: About,
};

export function Settings() {
  const active = settings.value ?? "general";
  const page = PAGES.find((p) => p.id === active)!;
  const Content = CONTENT[active];
  return <>
    <aside class="side" style={{ width: "284px" }} aria-label={t("Settings", "설정")}>
      <div class="bar" data-tauri-drag-region=""><button type="button" class="btn quiet back" title={t("Back (Esc)", "돌아가기 (Esc)")} onClick={closeSettings}><Icon name="arrow-left" />{t("Back", "돌아가기")}</button></div>
      <nav>{PAGES.map((p) => <button key={p.id} type="button" class="row" aria-current={p.id === active ? "page" : undefined} onClick={() => openSettings(p.id)}><Icon name={p.icon} size={17} color={`var(--${p.color})`} />{p.label()}</button>)}</nav>
    </aside>
    <main class="settings">
      <div class={classes("bar", nativeWindow && "with-controls")} data-tauri-drag-region=""><h1 data-tauri-drag-region="">{page.label()}</h1><div class="grow drag" data-tauri-drag-region="" /></div>
      <div class="sheet scroll" key={active}><div class="settings-page"><Content /></div></div>
    </main>
  </>;
}
