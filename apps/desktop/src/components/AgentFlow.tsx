// A conversation as a list that can be endless. Only the lines around the
// screen are there; empty space stands for the others. While the user is at the
// end it stays there, and anywhere else what they read never moves.

import type { AgentStep } from "@worky/protocol";
import type { RefObject } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { lineOf, rowsOf, type Row } from "../lib/agentRows.ts";
import { drawn, lineAt, placesOf, short, type Anchor, type Drawn } from "../lib/agentWindow.ts";
import { MOST } from "../lib/agentPages.ts";
import { t } from "../lib/i18n.ts";
import { classes, debounce } from "../lib/util.ts";
import { RowView, StageContext, type Stage } from "./AgentRows.tsx";
import { Icon } from "./Icons.tsx";

/** What a line is taken to be high until it was drawn. */
const LINE = 36;
/** So near to the end counts as being there. */
const NEAR = 24;
/** From so far on there is a button that leads back. */
const FAR = 240;

export interface FlowControl {
  toEnd: () => void;
  page: (by: number) => void;
}

const heightOf = (row: Row, heights: Map<string, number>) => heights.get(row.key) ?? (row.kind === "gap" ? row.gap.height : LINE);

export function AgentFlow({ stage: given, label, control, onType }: { stage: Stage; label: string; control: RefObject<FlowControl | null>; onType: (event: KeyboardEvent) => void }) {
  const { feed, all } = given;
  const items = feed.items.value;
  const rows = useMemo(() => rowsOf(items, all), [items, all]);
  const [, redraw] = useState(0);
  const [far, setFar] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const kept = useRef({
    heights: new Map<string, number>(), stick: true, anchor: null as Anchor | null, top: 0, view: 800, rows, all, held: false, goes: 0,
    places: [0] as number[], range: { from: 0, to: 0 } as Drawn, begun: feed.begun.value,
  }).current;
  if (kept.all !== all) kept.heights.clear();
  if (kept.begun !== feed.begun.value) { kept.stick = true; kept.anchor = null; kept.begun = feed.begun.value; }
  kept.rows = rows;
  kept.all = all;

  /** The line the anchor is about, also when it is part of another line now. */
  const anchored = (): number => {
    const { anchor } = kept;
    if (!anchor) return -1;
    const same = rows.findIndex((row) => row.key === anchor.key);
    if (same >= 0) return same;
    const at = new Map(rows.flatMap((row, i) => row.steps.map((step) => [step.id, i] as const)));
    for (const id of anchor.ids) if (at.has(id)) return at.get(id)!;
    return -1;
  };
  // Which lines are drawn follows from where the user is, and from nothing that was before.
  const places = placesOf(rows.map((row) => heightOf(row, kept.heights)));
  const at = kept.stick ? -1 : anchored();
  const top = at >= 0 ? places[at]! - kept.anchor!.offset : kept.stick ? places.at(-1)! - kept.view : kept.top;
  const range = drawn(places, Math.max(0, top), kept.view, kept.view);
  kept.places = places;
  kept.range = range;

  const stage = useMemo((): Stage => ({
    ...given,
    reads: () => !kept.stick,
    hold: (element) => {
      const line = element.closest<HTMLElement>("[data-line]");
      const box = scroller.current;
      if (!line || !box) return;
      const row = kept.rows.find((row) => row.key === line.dataset.line);
      kept.anchor = { key: line.dataset.line!, ids: row?.steps.map((step) => step.id) ?? [], offset: line.getBoundingClientRect().top - box.getBoundingClientRect().top };
      kept.stick = false;
      kept.held = true;
    },
  }), [given]);

  /** Remembers which line is at the top of the screen, and how far it is above it. */
  const mark = () => {
    const above = scroller.current!.getBoundingClientRect().top - inner.current!.getBoundingClientRect().top;
    // From the places and not from what is drawn: who scrolls far at once is where nothing is yet.
    const from = lineAt(kept.places, above);
    const row = kept.rows[from];
    // The steps after it too, in case it is left out later.
    kept.anchor = row ? { key: row.key, ids: kept.rows.slice(from, from + 30).flatMap((row) => row.steps.map((step: AgentStep) => step.id)), offset: kept.places[from]! - above } : null;
  };

  /** Reads what comes into sight and is not there. */
  const fetch = () => {
    const box = scroller.current!;
    if (box.scrollTop < box.clientHeight && kept.range.from === 0) void feed.readOlder();
    for (const row of kept.rows.slice(kept.range.from, kept.range.to)) if (row.kind === "gap") void feed.fill(row.gap.gap);
  };

  /** Measures what is drawn, sets the empty space right and puts the user back to where they were. */
  const settle = () => {
    const box = scroller.current;
    const lines = inner.current;
    if (!box || !lines) return;
    kept.view = box.clientHeight || kept.view;
    let changed = false;
    for (const line of lines.children) {
      const key = (line as HTMLElement).dataset.line!;
      const height = line.getBoundingClientRect().height;
      if (Math.abs((kept.heights.get(key) ?? -1) - height) > 0.1) { kept.heights.set(key, height); changed = true; }
    }
    if (changed) kept.places = placesOf(kept.rows.map((row) => heightOf(row, kept.heights)));
    const { from, to } = kept.range;
    const end = kept.places.at(-1)!;
    lines.style.paddingTop = kept.places[from]! + "px";
    lines.style.paddingBottom = end - kept.places[to]! + "px";
    if (kept.stick) box.scrollTop = box.scrollHeight;
    else if (kept.anchor) {
      const line = lines.children[anchored() - from];
      const offset = () => (line ? line.getBoundingClientRect().top - box.getBoundingClientRect().top - kept.anchor!.offset : 0);
      const off = offset();
      if (!line) mark();
      if (Math.abs(off) > 0.5) {
        box.scrollTop += off;
        // There is too little under it for that. Then it is where it is.
        if (Math.abs(offset()) > 1) mark();
      }
      if (kept.held) {
        // The end may have come to the user by what they folded.
        kept.held = false;
        if (box.scrollHeight - box.scrollTop - box.clientHeight < 2) kept.stick = true;
      }
    }
    kept.top = box.scrollTop;
    setFar(!kept.stick && box.scrollHeight - box.scrollTop - box.clientHeight > FAR);
    // The lines were higher or lower than they were taken to be. A few goes are enough,
    // and the next change of anything has another.
    if (short(kept.places, kept.range, kept.top, kept.view, kept.view) && kept.goes++ < 5) redraw((n) => n + 1);
    else {
      kept.goes = 0;
      fetch();
    }
  };

  const settleNow = useRef(settle);
  settleNow.current = settle;
  useLayoutEffect(settle);
  useLayoutEffect(() => {
    const box = scroller.current!;
    // Lines that change by themselves, such as when an output comes in.
    const observer = new ResizeObserver(() => settleNow.current());
    observer.observe(box);
    observer.observe(inner.current!);
    feed.near = () => (kept.stick ? undefined : kept.anchor?.ids[0]);
    return () => {
      observer.disconnect();
      feed.near = () => undefined;
    };
  }, [feed]);

  // What is far away goes once the user has come to rest.
  const tidy = useMemo(() => debounce(() => {
    if (feed.size <= MOST.steps / 2) return;
    const shown = kept.rows.slice(kept.range.from, kept.range.to).flatMap((row) => row.steps);
    feed.trim(shown[0]?.id, shown.at(-1)?.id, (steps) => {
      const some = new Set(steps.map((step) => step.id));
      return kept.rows.reduce((sum, row) => (row.steps[0] && some.has(row.steps[0].id) ? sum + heightOf(row, kept.heights) : sum), 0);
    });
    if (kept.heights.size > 2 * MOST.steps) {
      const now = new Set(kept.rows.map((row) => row.key));
      for (const key of kept.heights.keys()) if (!now.has(key)) kept.heights.delete(key);
    }
  }, 250), [feed]);
  useEffect(() => { tidy(); }, [items]);
  useEffect(() => () => tidy.cancel(), [tidy]);

  const onScroll = () => {
    const box = scroller.current;
    // The event can come when the tab was just changed.
    if (!box) return;
    const up = box.scrollTop < kept.top - 0.5;
    const down = box.scrollTop > kept.top + 0.5;
    if (!up && !down) return;
    const left = box.scrollHeight - box.scrollTop - box.clientHeight;
    kept.stick = up ? left < 2 : left < NEAR || kept.stick;
    kept.top = box.scrollTop;
    kept.held = false;
    setFar(!kept.stick && left > FAR);
    mark();
    if (short(kept.places, kept.range, kept.top, kept.view, kept.view)) redraw((n) => n + 1);
    else fetch();
    tidy();
  };

  const toEnd = () => {
    kept.stick = true;
    redraw((n) => n + 1);
  };
  control.current = {
    toEnd,
    page: (by) => scroller.current?.scrollBy({ top: by * Math.max(80, kept.view - 60) }),
  };

  return (
    <StageContext.Provider value={stage}>
      <div class="cli-flow" ref={scroller} role="region" aria-label={label} tabIndex={0} onScroll={onScroll}
        onKeyDown={(e) => {
          if (e.key === "End" && !e.ctrlKey) { e.preventDefault(); toEnd(); }
          else if (e.target === e.currentTarget) onType(e);
        }}>
        <div class="cli-lines" ref={inner}>
          {rows.slice(range.from, range.to).map((row) => <div class={classes("cli-line", lineOf(row))} key={row.key} data-line={row.key} style={row.kind === "gap" ? { height: row.gap.height } : undefined}><RowView row={row} /></div>)}
        </div>
      </div>
      {far && <div class="cli-end"><button type="button" class="ib" aria-label={t("To the end", "맨 아래로")} title={t("To the end (End)", "맨 아래로 (End)")} onClick={() => { toEnd(); scroller.current?.focus({ preventScroll: true }); }}><Icon name="chevron-down" /></button></div>}
    </StageContext.Provider>
  );
}
