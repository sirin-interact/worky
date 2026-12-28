// Finding and replacing in the file on screen.

import {
  closeSearchPanel, findNext, findPrevious, getSearchQuery, replaceAll, replaceNext, SearchQuery, setSearchQuery,
} from "@codemirror/search";
import type { EditorState } from "@codemirror/state";
import type { EditorView, Panel } from "@codemirror/view";
import { render } from "preact";
import { useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { Icon } from "./Icons.tsx";

/** Beyond this many the exact number says nothing any more. */
const MOST = 999;

function count(state: EditorState, query: SearchQuery): { all: number; at: number } {
  if (!query.valid) return { all: 0, at: 0 };
  const cursor = query.getCursor(state) as Iterator<{ from: number; to: number }>;
  const here = state.selection.main;
  let all = 0;
  let at = 0;
  for (let next = cursor.next(); !next.done && all <= MOST; next = cursor.next()) {
    all++;
    if (next.value.from === here.from && next.value.to === here.to) at = all;
  }
  return { all, at };
}

function Find({ view, query, all, at }: { view: EditorView; query: SearchQuery; all: number; at: number }) {
  const [replacing, setReplacing] = useState(false);
  const change = (next: Partial<ConstructorParameters<typeof SearchQuery>[0]>) => {
    const { search, replace, caseSensitive, regexp, wholeWord } = query;
    view.dispatch({ effects: setSearchQuery.of(new SearchQuery({ search, replace, caseSensitive, regexp, wholeWord, ...next })) });
  };
  const toggle = (field: "caseSensitive" | "wholeWord" | "regexp", text: string, label: string) =>
    <button type="button" class="ib s case" aria-pressed={query[field]} aria-label={label} title={label} onClick={() => change({ [field]: !query[field] })}>{text}</button>;
  const bad = !!query.search && !query.valid;
  return (
    <div class="find" onKeyDown={(e) => {
      if (e.isComposing) return;
      if (e.key === "Escape") { e.preventDefault(); closeSearchPanel(view); view.focus(); }
      if (e.key === "F3") { e.preventDefault(); (e.shiftKey ? findPrevious : findNext)(view); }
    }}>
      <button type="button" class="ib s" aria-expanded={replacing} aria-label={t("Replace", "바꾸기")} title={t("Replace", "바꾸기")} onClick={() => setReplacing(!replacing)}><Icon name={replacing ? "chevron-down" : "chevron-right"} size={14} /></button>
      <div class="find-fields">
        <div class="find-line">
          <label class={bad ? "box s bad" : "box s"}>
            <input main-field="true" class="mono" aria-label={t("Find", "찾기")} placeholder={t("Find", "찾기")} value={query.search} spellcheck={false}
              onInput={(e) => change({ search: e.currentTarget.value })}
              onKeyDown={(e) => { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); (e.shiftKey ? findPrevious : findNext)(view); } }} />
            {query.search && <span class="aside num">{all > MOST ? MOST + "+" : at ? `${at} / ${all}` : all}</span>}
            {toggle("caseSensitive", "Aa", t("Match case", "대소문자 구분"))}{toggle("wholeWord", "ab", t("Whole words", "단어 단위"))}{toggle("regexp", ".*", t("Regular expression", "정규식"))}
          </label>
          <button type="button" class="ib s" disabled={!all} aria-label={t("Previous", "이전")} title={t("Previous (Shift+Enter)", "이전 (Shift+Enter)")} onClick={() => findPrevious(view)}><Icon name="chevron-up" /></button>
          <button type="button" class="ib s" disabled={!all} aria-label={t("Next", "다음")} title={t("Next (Enter)", "다음 (Enter)")} onClick={() => findNext(view)}><Icon name="chevron-down" /></button>
          <button type="button" class="ib s" aria-label={t("Close", "닫기")} title={t("Close (Esc)", "닫기 (Esc)")} onClick={() => { closeSearchPanel(view); view.focus(); }}><Icon name="x" size={15} /></button>
        </div>
        {replacing && <div class="find-line">
          <label class="box s"><input class="mono" aria-label={t("Replace with", "바꿀 내용")} placeholder={t("Replace with", "바꿀 내용")} value={query.replace} spellcheck={false}
            onInput={(e) => change({ replace: e.currentTarget.value })} onKeyDown={(e) => { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); replaceNext(view); } }} /></label>
          <button type="button" class="btn quiet s" disabled={!all} onClick={() => replaceNext(view)}>{t("Replace", "바꾸기")}</button>
          <button type="button" class="btn quiet s" disabled={!all} onClick={() => replaceAll(view)}>{t("All", "모두")}</button>
        </div>}
      </div>
    </div>
  );
}

export function findPanel(view: EditorView): Panel {
  const dom = document.createElement("div");
  const draw = () => {
    const query = getSearchQuery(view.state);
    render(<Find view={view} query={query} {...count(view.state, query)} />, dom);
  };
  draw();
  return {
    dom,
    top: true,
    mount: () => dom.querySelector<HTMLInputElement>("[main-field]")?.select(),
    update: (update) => {
      const changed = update.docChanged || update.selectionSet || getSearchQuery(update.startState) !== getSearchQuery(update.state);
      if (changed) draw();
    },
    destroy: () => render(null, dom),
  };
}
