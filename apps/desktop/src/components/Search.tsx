// A search through the contents of the task's files.

import type { SearchMatch } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { docKey, reveal } from "../lib/docs.ts";
import { many, t } from "../lib/i18n.ts";
import { baseName, dirName, join } from "../lib/paths.ts";
import { clientOf, openFile, type Workspace } from "../lib/store.ts";
import { changeMode } from "../lib/ui.ts";
import { debounce } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { viewerOf } from "../lib/viewers.ts";
import { FileMark, Icon } from "./Icons.tsx";

/**
 * Where to start showing a matched line, so the match is in view in a narrow
 * panel: a little before it, and never in the indentation. Wide characters,
 * such as Korean ones, take two columns.
 */
function excerptStart(match: SearchMatch): number {
  const lead = match.text.length - match.text.trimStart().length;
  let at = match.start;
  for (let columns = 14; at > lead && columns > 0; at--) {
    columns -= match.text.charCodeAt(at - 1) > 0x2e7f ? 2 : 1;
  }
  return Math.max(lead, at);
}

interface Results {
  groups: { path: string; rows: SearchMatch[] }[];
  hits: number;
  truncated: boolean;
}

export function Search({ ws }: { ws: Workspace }) {
  const [text, setText] = useState("");
  const [exact, setExact] = useState(false);
  const [results, setResults] = useState<Results | null>(null);
  const [failure, setFailure] = useState("");
  const [attempt, retry] = useState(0);
  const [busy, setBusy] = useState(false);
  const turn = useRef(0);

  const search = useRef(
    debounce((workspace: Workspace, query: string, caseSensitive: boolean) => {
      const mine = ++turn.current;
      setBusy(true);
      clientOf(workspace.hostId)
        .request("fs.search", { root: workspace.path, query, kind: "content", caseSensitive })
        .then((result) => {
          if (mine !== turn.current) return; // a newer search is on its way
          const groups: Results["groups"] = [];
          for (const match of result.matches ?? []) {
            const last = groups[groups.length - 1];
            if (last && last.path === match.path) last.rows.push(match);
            else groups.push({ path: match.path, rows: [match] });
          }
          setResults({ groups, hits: result.matches?.length ?? 0, truncated: result.truncated });
          setBusy(false);
        })
        .catch((error) => {
          if (mine !== turn.current) return;
          setBusy(false);
          setFailure(messageFor(error));
        });
    }, 250),
  );
  useEffect(() => {
    setFailure("");
    setResults(null);
    if (text === "") {
      search.current.cancel();
      turn.current++;
      setBusy(false);
    } else {
      search.current(ws, text, exact);
    }
    return () => { turn.current++; search.current.cancel(); };
  }, [text, exact, ws.key, attempt]);

  const open = (match: SearchMatch) => {
    const path = join(ws.path, match.path, ws.host.os);
    openFile(ws, path);
    // A line number means something in the source, not in a rendered page.
    if (viewerOf(path)?.text) changeMode(docKey(ws.hostId, path), "source");
    reveal(docKey(ws.hostId, path), match.line);
  };

  const none = text !== "" && results !== null && !busy && results.hits === 0;
  return <>
    <div class="finder">
      <label class="box s"><Icon name="search" size={15} color="var(--dim)" />
        <input type="text" id="content-query" aria-label={t("Search in files", "파일 내용 검색")} placeholder={t("Search in files", "파일 내용 검색")} spellcheck={false} value={text}
          onInput={(e) => setText(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === "Escape" && !e.isComposing) setText(""); }} />
        <button type="button" class="ib s case" aria-pressed={exact} aria-label={t("Match case", "대소문자 구분")} title={t("Match case", "대소문자 구분")} onClick={() => setExact(!exact)}>Aa</button>
      </label>
    </div>
    {failure ? <p class="note inset" role="alert">{failure}<br /><button type="button" class="link" onClick={() => retry(attempt + 1)}>{t("Try again", "다시 시도")}</button></p>
      : text !== "" && <p class="note inset num" aria-live="polite">{results === null || busy ? t("Searching…", "검색 중…") : none ? t("No results", "결과가 없습니다")
        : t(`${results.hits}${results.truncated ? "+" : ""} in ${many(results.groups.length, "file", "files", "")}`, `파일 ${results.groups.length}개에서 ${results.hits}건${results.truncated ? " 이상" : ""}`)}</p>}
    <div class="list scroll">
      {results?.groups.map((group) => (
        <section key={group.path} class="result">
          <h3 title={group.path}><FileMark path={group.path} /><span class="name">{baseName(group.path)}</span><span class="cut grow aside">{dirName(group.path)}</span><span class="aside num">{group.rows.length}</span></h3>
          {group.rows.map((match, i) => {
            const from = excerptStart(match);
            return (
              <button key={i} type="button" class="hit mono" onClick={() => open(match)}>
                <span class="line-number">{match.line}</span>
                <span class="cut">{match.text.slice(from, match.start)}<mark>{match.text.slice(match.start, match.end)}</mark>{match.text.slice(match.end)}</span>
              </button>
            );
          })}
        </section>
      ))}
    </div>
  </>;
}
