// The code editor. One editor view shows whichever file's tab is in front;
// each file keeps its own state, with its undo history, while it is away.

import { closeBrackets, closeBracketsKeymap } from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import {
  bracketMatching,
  foldGutter,
  indentOnInput,
  indentUnit,
  LanguageDescription,
  syntaxHighlighting,
} from "@codemirror/language";
import { languages } from "@codemirror/language-data";
import { highlightSelectionMatches, openSearchPanel, search, searchKeymap } from "@codemirror/search";
import { Compartment, EditorState, RangeSet, RangeSetBuilder, StateEffect, StateField, type Extension } from "@codemirror/state";
import {
  drawSelection,
  EditorView,
  gutter,
  GutterMarker,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightWhitespace,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import { classHighlighter } from "@lezer/highlight";
import { useEffect, useRef } from "preact/hooks";

import { cursorInfo, editorSearch, lineEdits } from "../lib/docViews.ts";
import { t } from "../lib/i18n.ts";
import { currentText, difference, docs, keepState, keptState, rememberScroll, restoreScroll, revealed, saveAll, saveDoc, savedText, takeReveal, writers } from "../lib/docs.ts";
import { prefs } from "../lib/preferences.ts";
import { current, frontTab } from "../lib/store.ts";
import type { EditedLines } from "../lib/patch.ts";
import { baseName } from "../lib/paths.ts";
import { findPanel } from "./FindPanel.tsx";
import { paths } from "./iconPaths.ts";

const language = new Compartment();
const options = new Compartment();

function editorOptions(prose: boolean): Extension {
  const p = prefs.peek();
  return [
    p.numbers ? [lineNumbers(), highlightActiveLineGutter()] : [],
    indentUnit.of(p.tabs ? "\t" : " ".repeat(p.tabWidth)),
    EditorState.tabSize.of(p.tabWidth),
    p.showWhitespace ? highlightWhitespace() : [],
    prose || p.wrap ? EditorView.lineWrapping : [],
  ];
}

const look = EditorView.theme({
  "&": { height: "100%", color: "var(--soft)", backgroundColor: "transparent", fontSize: "var(--code-size, 14px)" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "var(--mono)", lineHeight: "1.6", letterSpacing: "0", wordBreak: "normal" },
  ".cm-content": { padding: "10px 0 24px", caretColor: "var(--text)" },
  ".cm-line": { padding: "0 20px 0 6px" },
  ".cm-gutters": { backgroundColor: "var(--main)", border: "none", color: "var(--dim)" },
  ".cm-edits": { width: "14px" },
  ".cm-edits .cm-gutterElement": { boxSizing: "border-box", marginLeft: "8px", borderLeft: "2px solid transparent" },
  ".cm-edits .cm-added": { borderLeftColor: "color-mix(in oklab, var(--plus) 75%, transparent)" },
  ".cm-edits .cm-removed": { borderLeftColor: "transparent", boxShadow: "inset 6px 0 0 -4px transparent, 0 -1px 0 0 var(--minus)", width: "6px" },
  ".cm-lineNumbers .cm-gutterElement": { minWidth: "38px", padding: "0" },
  ".cm-foldGutter": { width: "20px" },
  ".cm-foldGutter .cm-gutterElement": { display: "grid", placeItems: "center", opacity: "0", transition: "opacity .12s" },
  ".cm-gutters:hover .cm-foldGutter .cm-gutterElement, .cm-foldGutter .cm-gutterElement:has([aria-expanded=false])": { opacity: "1" },
  ".cm-foldPlaceholder": { margin: "0 4px", padding: "0 6px", border: "0", borderRadius: "var(--r1)", backgroundColor: "var(--sel)", color: "var(--muted)" },
  ".cm-activeLine": { backgroundColor: "var(--hov)" },
  ".cm-activeLineGutter": { backgroundColor: "var(--hov)", color: "var(--soft)" },
  ".cm-cursor, .cm-dropCursor": { borderLeft: "1.5px solid var(--text)" },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground": { backgroundColor: "color-mix(in oklab, var(--sky) 28%, transparent)" },
  ".cm-selectionMatch": { backgroundColor: "var(--sel)" },
  ".cm-searchMatch": { backgroundColor: "color-mix(in oklab, var(--wait) 28%, transparent)", borderRadius: "3px" },
  ".cm-searchMatch.cm-searchMatch-selected": { backgroundColor: "color-mix(in oklab, var(--wait) 55%, transparent)" },
  ".cm-matchingBracket, &.cm-focused .cm-matchingBracket": { backgroundColor: "var(--sel)", outline: "none" },
  ".cm-nonmatchingBracket, &.cm-focused .cm-nonmatchingBracket": { backgroundColor: "transparent", color: "var(--del)" },
  ".cm-highlightSpace": { backgroundImage: "radial-gradient(circle at 50% 55%, var(--dim) 15%, transparent 5%)" },
  ".cm-panels": { backgroundColor: "transparent", color: "inherit" },
  ".cm-panels.cm-panels-top": { borderBottom: "1px solid var(--seam)" },
});

/** The arrow beside a block that can be folded. */
function foldMarker(open: boolean): HTMLElement {
  const marker = document.createElement("span");
  marker.setAttribute("aria-expanded", String(open));
  marker.title = open ? t("Fold", "접기") : t("Unfold", "펼치기");
  marker.innerHTML = `<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="${paths[open ? "chevron-down" : "chevron-right"]}"/></svg>`;
  return marker;
}

class EditMarker extends GutterMarker {
  constructor(readonly elementClass: string) { super(); }
}
const addedMark = new EditMarker("cm-added");
const removedMark = new EditMarker("cm-removed");
const setEdits = StateEffect.define<EditedLines>();

/** Marks along the edge for lines that git says are different. */
const edits = StateField.define<RangeSet<GutterMarker>>({
  create: () => RangeSet.empty,
  update(marks, tr) {
    let next = marks.map(tr.changes);
    for (const effect of tr.effects) {
      if (!effect.is(setEdits)) continue;
      const { doc } = tr.state;
      const { added, removed } = effect.value;
      const lines = [...added.map((n) => [n, addedMark] as const), ...removed.map((n) => [Math.min(n, doc.lines), removedMark] as const)];
      const builder = new RangeSetBuilder<GutterMarker>();
      for (const [n, mark] of lines.filter(([n]) => n <= doc.lines).sort((a, b) => a[0] - b[0])) builder.add(doc.line(n).from, doc.line(n).from, mark);
      next = builder.finish();
    }
    return next;
  },
});

function baseExtensions(key: string): Extension {
  return [
    foldGutter({ markerDOM: foldMarker }),
    edits,
    highlightActiveLine(),
    history(),
    drawSelection(),
    indentOnInput(),
    bracketMatching(),
    closeBrackets(),
    search({ top: true, createPanel: findPanel }),
    highlightSelectionMatches(),
    syntaxHighlighting(classHighlighter),
    language.of([]),
    // Only what docs.ts takes for the end of a line is one. A lone carriage return,
    // as logs have them, is a letter, or the text would differ from the file at once.
    EditorState.lineSeparator.of("\n"),
    EditorView.clipboardInputFilter.of((text) => text.replace(/\r\n?/g, "\n")),
    look,
    EditorView.domEventHandlers({
      keydown(event) {
        if (event.code !== "KeyS" || event.altKey || event.isComposing || !(event.ctrlKey || event.metaKey)) return false;
        if (event.shiftKey) void saveAll();
        else void saveDoc(key);
        return true;
      },
    }),
    keymap.of([
      ...closeBracketsKeymap,
      ...defaultKeymap,
      ...historyKeymap,
      // With Shift, Ctrl+G opens the changes. Shift+F3 goes back as well.
      ...searchKeymap.map((binding) => (binding.key === "Mod-g" ? { ...binding, shift: undefined } : binding)),
      indentWithTab,
    ]),
  ];
}

function report(key: string, state: EditorState, name: string): void {
  const head = state.selection.main.head;
  const line = state.doc.lineAt(head);
  cursorInfo.value = { key, line: line.number, column: head - line.from + 1, language: name };
}

interface Props {
  docKey: string;
  /** Wraps long lines, for prose such as Markdown. */
  wrap?: boolean;
  onEdit?: () => void;
}

export function CodeEditor({ docKey, wrap = false, onEdit }: Props) {
  const changed = useRef(onEdit);
  changed.current = onEdit;
  const parent = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const shown = useRef("");
  const names = useRef(new Map<string, string>());
  const doc = docs.value[docKey];
  const version = doc?.revision ?? 0;
  const pending = revealed.value;

  useEffect(() => {
    const editor = new EditorView({
      parent: parent.current!,
      dispatch: (tr) => {
        editor.update([tr]);
        if (shown.current && (tr.docChanged || tr.selection)) {
          if (tr.docChanged) {
            keepState(shown.current, editor.state);
            changed.current?.();
          }
          report(shown.current, editor.state, names.current.get(shown.current) ?? "");
        }
      },
    });
    view.current = editor;
    const onFocus = () => report(shown.current, editor.state, names.current.get(shown.current) ?? "");
    const onScroll = () => rememberScroll(shown.current, editor.scrollDOM);
    const find = () => { editor.focus(); openSearchPanel(editor); };
    editorSearch.set(docKey, find);
    // What is written in the document view goes through here, so that the two stay one text.
    const write = (text: string) => {
      if (shown.current !== docKey) return false;
      editor.dispatch({ changes: difference(editor.state.sliceDoc(), text) });
      return true;
    };
    writers.set(docKey, write);
    editor.dom.addEventListener("focusin", onFocus);
    editor.scrollDOM.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      if (shown.current) keepState(shown.current, editor.state);
      if (editorSearch.get(docKey) === find) editorSearch.delete(docKey);
      if (writers.get(docKey) === write) writers.delete(docKey);
      editor.scrollDOM.removeEventListener("scroll", onScroll);
      editor.dom.removeEventListener("focusin", onFocus);
      editor.destroy();
      view.current = null;
      shown.current = "";
    };
  }, []);

  // Swap in the state of the file whose tab came to the front.
  useEffect(() => {
    const editor = view.current;
    if (!editor || !doc || doc.status !== "ready" || doc.unreadable) return;
    if (shown.current === docKey) {
      // The same file was read from disk again: follow it.
      const text = savedText(docKey);
      if (!doc.dirty && editor.state.sliceDoc() !== text) {
        editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: text } });
        keepState(docKey, editor.state);
      }
      return;
    }
    if (shown.current) keepState(shown.current, editor.state);
    shown.current = docKey;

    const kept = keptState(docKey);
    editor.setState(
      kept ??
        EditorState.create({
          doc: currentText(docKey),
          // The numbers come before the arrows that fold.
          extensions: [gutter({ class: "cm-edits", markers: (view) => view.state.field(edits) }), options.of(editorOptions(wrap)), baseExtensions(docKey)],
        }),
    );
    const isCurrent = () => frontTab.peek()?.path === doc.path && current.peek()?.hostId === doc.hostId;
    if (isCurrent()) {
      report(docKey, editor.state, names.current.get(docKey) ?? "");
      editor.focus();
    }
    restoreScroll(docKey, editor.scrollDOM);

    if (!kept || !names.current.has(docKey)) {
      const description = LanguageDescription.matchFilename(languages, baseName(doc.path));
      if (description) {
        if (isCurrent()) report(docKey, editor.state, description.name);
        names.current.set(docKey, description.name);
        void description.load().then((support) => {
          if (view.current === editor && shown.current === docKey) {
            editor.dispatch({ effects: language.reconfigure(support) });
            keepState(docKey, editor.state);
            if (isCurrent()) report(docKey, editor.state, description.name);
          }
        });
      }
    }
  }, [docKey, doc?.status, version]);

  const preferences = prefs.value;
  useEffect(() => {
    const editor = view.current;
    if (!editor || shown.current !== docKey || doc?.status !== "ready") return;
    editor.dispatch({ effects: options.reconfigure(editorOptions(wrap)) });
    editor.requestMeasure();
  }, [preferences, docKey, doc?.status, wrap]);

  const changedLines = lineEdits.value[docKey];
  useEffect(() => {
    const editor = view.current;
    if (!editor || shown.current !== docKey || doc?.status !== "ready" || doc.dirty) return;
    if (editor.state.field(edits, false)) editor.dispatch({ effects: setEdits.of(changedLines ?? { added: [], removed: [] }) });
  }, [changedLines, docKey, doc?.status, version, doc?.dirty]);

  // Jump to a line asked for by a search result.
  useEffect(() => {
    const editor = view.current;
    if (!editor || shown.current !== docKey) return;
    const line = takeReveal(docKey);
    if (line === undefined) return;
    const at = editor.state.doc.line(Math.min(Math.max(line, 1), editor.state.doc.lines));
    editor.dispatch({
      selection: { anchor: at.from },
      effects: EditorView.scrollIntoView(at.from, { y: "center" }),
    });
    editor.focus();
  }, [docKey, doc?.status, version, pending]);

  return <div class="editor" style={{ "--code-size": preferences.editorSize + "px" }} ref={parent} />;
}
