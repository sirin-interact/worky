// A session's terminal. It exists only while its tab is in front: the daemon
// keeps the output, so a terminal that is not on screen costs nothing here.

import { FitAddon } from "@xterm/addon-fit";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import { WebglAddon } from "@xterm/addon-webgl";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import type { Frame, Session } from "@worky/protocol";
import { useEffect, useRef } from "preact/hooks";

import { RequestError } from "../lib/daemon.ts";
import { agentOf, isShell } from "../lib/agents.ts";
import { terminals } from "../lib/docViews.ts";
import { t } from "../lib/i18n.ts";
import { prefs, showsUsage } from "../lib/preferences.ts";
import { geminiQuota } from "../lib/usage.ts";
import { recordGemini } from "../lib/usageFeed.ts";
import { clientOf, markSeen, theme, type Host } from "../lib/store.ts";
import { openLink } from "../lib/ui.ts";
import { debounce } from "../lib/util.ts";

const EMPTY = new Uint8Array(0);
/** How much history to ask for when a terminal is opened. */
const BACKLOG = 2 * 1024 * 1024;

const encoder = new TextEncoder();

function css(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

function palette(): ITheme {
  const ansi = theme.value === "paper"
    ? ["#1b1a1e", "#b8372e", "#23794a", "#a8650a", "#2b6cc4", "#7552cf", "#1d7480", "#625f69",
       "#6e6b75", "#c9473d", "#2c8a56", "#b46d0d", "#3a7cd6", "#8664dc", "#27858f", "#1b1a1e"]
    : ["#45424e", "#f08a83", "#8ed3a0", "#f0bd7c", "#8fbdf5", "#bcaaf2", "#86d0d6", "#d2d0d9",
       "#8a8795", "#f6a9a3", "#abe0b8", "#f6d09f", "#b0d1f9", "#d0c3f8", "#a8e0e4", "#f7f6f9"];
  const names = ["black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"] as const;
  const colors: Record<string, string> = {};
  names.forEach((name, i) => {
    colors[name] = ansi[i]!;
    colors["bright" + name[0]!.toUpperCase() + name.slice(1)] = ansi[i + 8]!;
  });
  return {
    ...colors,
    background: css("--main"),
    foreground: css("--soft"),
    cursor: css("--text"),
    cursorAccent: css("--main"),
    selectionBackground: css("--sky") + "4d",
    scrollbarSliderBackground: css("--text") + "24",
    scrollbarSliderHoverBackground: css("--text") + "3d",
    scrollbarSliderActiveBackground: css("--text") + "3d",
  };
}

/** On paper, a program's pale grey would be hard to read. */
const contrast = () => (theme.value === "paper" ? 4.5 : 1);

interface Props {
  host: Host;
  session: Session;
  /** Whether it gets the focus once it is drawn, where there can be another one for it. */
  takes?: () => boolean;
}

export function TerminalView({ host, session, takes }: Props) {
  const frame = useRef<HTMLDivElement>(null);
  const mount = useRef<HTMLDivElement>(null);
  // The newest props, for callbacks that outlive a render.
  const latest = useRef({ host, session });
  latest.current = { host, session };
  const control = useRef<{ attach: () => void } | null>(null);

  useEffect(() => {
    const term = new Terminal({
      allowProposedApi: true,
      cols: session.cols,
      rows: session.rows,
      fontFamily: "'Worky Mono', ui-monospace, Menlo, Consolas, monospace",
      fontWeightBold: 500,
      fontSize: prefs.peek().terminalSize,
      lineHeight: 1.3,
      scrollback: prefs.peek().scrollback,
      cursorBlink: prefs.peek().cursorBlink,
      cursorStyle: prefs.peek().cursorStyle as "bar" | "underline" | "block",
      theme: palette(),
      minimumContrastRatio: contrast(),
      // A link that a program wrote can say something else than where it leads.
      linkHandler: {
        activate: (_event, address) => openLink(address),
        hover: (_event, address) => { if (mount.current) mount.current.title = address; },
        leave: () => mount.current?.removeAttribute("title"),
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.loadAddon(new Unicode11Addon());
    term.unicode.activeVersion = "11";
    term.open(mount.current!);
    try {
      const webgl = new WebglAddon();
      webgl.onContextLoss(() => webgl.dispose());
      term.loadAddon(webgl);
    } catch {
      // The DOM renderer is slower and works everywhere.
    }

    const client = clientOf(host.config.id);
    let channel = -1;
    let disposed = false;
    // Offsets into the session's output: just past what the terminal has
    // parsed, and the ends of the pieces it has been given but not parsed.
    let processed = -1;
    const inflight: number[] = [];

    const isOwner = () => latest.current.session.sizeOwner === latest.current.host.clientId;

    // What an agent has said so far sits next to where the user types, at the
    // bottom, until it fills the screen. A shell starts at the top, as ever,
    // and so does a program that has the whole screen for itself.
    const pinned = !isShell(session);
    let lift = 0;
    const emptyBelow = (): number => {
      const buffer = term.buffer.active;
      if (!pinned || buffer.type !== "normal" || buffer.baseY > 0) return 0;
      let last = term.rows - 1;
      while (last > buffer.cursorY && !buffer.getLine(last)?.translateToString(true)) last--;
      // Nothing written yet: there is nothing to move.
      if (last === 0 && !buffer.getLine(0)?.translateToString(true)) return 0;
      return term.rows - 1 - last;
    };

    /** Shrinks the terminal to fit when its size is somebody else's. */
    const layout = () => {
      const box = frame.current;
      const screen = mount.current?.querySelector<HTMLElement>(".xterm-screen");
      if (!box || !screen || !mount.current) return;
      const scale = Math.min(1, box.clientWidth / screen.offsetWidth, box.clientHeight / screen.offsetHeight);
      lift = emptyBelow();
      const down = Math.round((lift / term.rows) * screen.offsetHeight * scale);
      mount.current.style.transform = [down && `translateY(${down}px)`, scale < 1 && `scale(${scale})`].filter(Boolean).join(" ");
      mount.current.style.width = scale < 1 ? `${screen.offsetWidth}px` : "";
    };

    const apply = (cols: number, rows: number) => {
      if (term.cols !== cols || term.rows !== rows) term.resize(cols, rows);
      layout();
    };

    term.onRender(() => { if (emptyBelow() !== lift) layout(); });

    const gemini = agentOf(session).id === "gemini";
    let replayEnd = Infinity;
    let previousQuota = "";
    const inspectQuota = (live: boolean) => {
      if (disposed || document.hidden || !showsUsage(host.config.id, "gemini")) return;
      const buffer = term.buffer.active;
      if (buffer.viewportY !== buffer.baseY) return;
      const visible: string[] = [];
      for (let i = 0; i < term.rows; i++) {
        visible.push(buffer.getLine(buffer.viewportY + i)?.translateToString(true) ?? "");
      }
      const value = geminiQuota(visible.join("\n"));
      const key = value ? value.percent + "/" + value.minutes : "";
      if (live && value && key !== previousQuota) recordGemini(latest.current.host, value.percent, value.minutes);
      previousQuota = key;
    };
    const readQuota = debounce(() => inspectQuota(true), 250);

    const onFrame = (f: Frame) => {
      if (disposed) return;
      switch (f.type) {
        case "reset":
          // The terminal parses what it is given a little later. A reset or a
          // resize waits its turn behind the output that came before it.
          inflight.length = 0;
          term.write(EMPTY, () => {
            term.reset();
            apply(f.cols, f.rows);
            processed = f.offset;
          });
          break;
        case "state":
          term.write(f.payload);
          break;
        case "output":
          inflight.push(f.offset + f.payload.length);
          term.write(f.payload, () => {
            const end = inflight.shift();
            if (end === undefined) return;
            processed = end;
            if (gemini) {
              if (end === replayEnd) inspectQuota(false);
              if (end > replayEnd) readQuota();
            }
          });
          break;
        case "resize":
          term.write(EMPTY, () => apply(f.cols, f.rows));
          break;
      }
    };

    let attachedTo = "";
    let turn = 0; // what an attachment before this one still brings is not for us
    /** Whether the channel is one of this connection. The number of an earlier one can be anybody's. */
    const linked = () => channel >= 0 && attachedTo === client.hello?.clientId;
    const attach = () => {
      const connection = client.hello?.clientId ?? "";
      if (disposed || document.hidden || client.state !== "open" || attachedTo === connection) return;
      attachedTo = connection;
      const mine = ++turn;
      channel = -1; // a channel of an earlier connection means nothing now
      const sessionId = latest.current.session.id;
      // After a lost connection the stream goes on from where it stopped.
      const params = processed >= 0 ? { sessionId, fromOffset: processed } : { sessionId, backlog: BACKLOG };
      inflight.length = 0;
      readQuota.cancel();
      replayEnd = Infinity;
      client.attach(params, (f) => { if (mine === turn) onFrame(f); }).then(
        (result) => {
          if (disposed || mine !== turn) {
            client.detach(result.channel);
            return;
          }
          replayEnd = result.head;
          channel = result.channel;
          // Nobody is using the terminal at another size, so it may as
          // well fit this window.
          if (latest.current.session.sizeOwner === null) takeSize();
        },
        (error: RequestError) => {
          if (mine !== turn) return;
          attachedTo = "";
          if (error.code !== "disconnected") term.write(`\r\n\x1b[31m${error.message}\x1b[0m\r\n`);
        },
      );
    };

    // In a minimised window the browser lets the terminal parse only now and
    // then, and output would pile up. The daemon keeps it anyway, so the
    // terminal lets go and carries on from there when it is seen again.
    const onVisible = () => {
      if (!document.hidden) {
        term.write(EMPTY, attach); // after what is still to be parsed
        return;
      }
      turn++;
      if (channel >= 0) client.detach(channel);
      channel = -1;
      attachedTo = "";
    };
    document.addEventListener("visibilitychange", onVisible);

    /**
     * Makes the session the size of this view, on behalf of the user. An ended
     * session has no use for that unless the user is starting it again.
     */
    const takeSize = (starting = false) => {
      // A program that asked for it is told that the focus is gone, also when
      // that is because this view goes away.
      if (!mount.current || !linked() || (!starting && latest.current.session.status !== "running")) return;
      // What fits is measured without the scaling a borrowed size needs.
      mount.current.style.transform = "";
      mount.current.style.width = "";
      const want = fit.proposeDimensions();
      layout();
      if (!want || !Number.isFinite(want.cols) || want.cols < 2 || want.rows < 1) return;
      const s = latest.current.session;
      if (isOwner() && s.cols === want.cols && s.rows === want.rows) return;
      client.request("terminal.resize", { channel, cols: want.cols, rows: want.rows }).catch(() => {});
    };

    // The terminal reports typed input and its own answers to queries
    // through the same event. A query is seen by the handlers below just
    // before the terminal answers it, within one synchronous parse, so
    // anything reported until that parse has finished is an answer.
    let answering = false;
    const query = () => {
      if (!answering) {
        answering = true;
        queueMicrotask(() => (answering = false));
      }
      return false; // let the terminal handle it as usual
    };
    const parser = term.parser;
    const hooks = [
      parser.registerCsiHandler({ final: "c" }, query),
      parser.registerCsiHandler({ prefix: ">", final: "c" }, query),
      parser.registerCsiHandler({ prefix: "=", final: "c" }, query),
      parser.registerCsiHandler({ final: "n" }, query),
      parser.registerCsiHandler({ prefix: "?", final: "n" }, query),
      parser.registerCsiHandler({ intermediates: "$", final: "p" }, query),
      parser.registerCsiHandler({ prefix: "?", intermediates: "$", final: "p" }, query),
      parser.registerCsiHandler({ final: "t" }, query),
      parser.registerCsiHandler({ prefix: "?", final: "u" }, query),
      parser.registerCsiHandler({ prefix: ">", final: "q" }, query),
      parser.registerDcsHandler({ intermediates: "$", final: "q" }, query),
      parser.registerDcsHandler({ intermediates: "+", final: "q" }, query),
      ...[4, 10, 11, 12].map((code) => parser.registerOscHandler(code, query)),
    ];

    const send = (bytes: Uint8Array) => {
      if (!linked()) return;
      if (answering) {
        client.reply(channel, inflight[0] ?? Math.max(processed, 0), bytes);
        return;
      }
      if (!isOwner()) takeSize();
      client.input(channel, bytes);
    };
    term.onData((data) => send(encoder.encode(data)));
    term.onBinary((data) => send(Uint8Array.from(data, (ch) => ch.charCodeAt(0))));

    term.attachCustomKeyEventHandler((event) => {
      if (event.type !== "keydown") return true;
      const key = event.key.toLowerCase();
      const mod = event.ctrlKey && !event.altKey && !event.metaKey;
      // Copy when there is a selection: Ctrl+C with nothing selected still
      // interrupts the program.
      if (mod && key === "c" && (event.shiftKey || term.hasSelection())) {
        void navigator.clipboard.writeText(term.getSelection());
        term.clearSelection();
        return false;
      }
      // Leave paste to the browser, which hands the text to the terminal.
      if (mod && key === "v") return false;
      // The app's own key, which a program cannot tell from Ctrl+J.
      if (mod && event.shiftKey && key === "j") return false;
      return true;
    });

    const onResize = debounce(() => {
      if (disposed) return;
      if (isOwner()) takeSize();
      else layout();
    }, 60);
    const observer = new ResizeObserver(onResize);
    observer.observe(frame.current!);

    const onFocus = () => markSeen(latest.current.session.id);
    window.addEventListener("focus", onFocus);
    const stopTheme = theme.subscribe(() => {
      // The colours come from the style sheet, which follows the theme.
      requestAnimationFrame(() => {
        if (disposed) return;
        term.options.theme = palette();
        term.options.minimumContrastRatio = contrast();
      });
    });

    // Changed in the settings, or by another window, while this is on screen.
    const stopPrefs = prefs.subscribe((p) => {
      const size = term.options.fontSize !== p.terminalSize;
      Object.assign(term.options, { fontSize: p.terminalSize, scrollback: p.scrollback, cursorBlink: p.cursorBlink, cursorStyle: p.cursorStyle });
      if (size) onResize();
    });

    // After what is still to be parsed, which would come a second time otherwise.
    control.current = { attach: () => term.write(EMPTY, attach) };
    const view = {
      // Before a program runs, so that this terminal answers whatever the
      // program asks first.
      prepare: () => takeSize(true),
      focus: () => term.focus(),
    };
    terminals.set(session.id, view);
    attach();
    if (!takes || takes()) term.focus();
    markSeen(session.id);

    return () => {
      disposed = true;
      control.current = null;
      if (terminals.get(session.id) === view) terminals.delete(session.id);
      stopPrefs();
      onResize.cancel();
      readQuota.cancel();
      observer.disconnect();
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisible);
      stopTheme();
      hooks.forEach((h) => h.dispose());
      if (channel >= 0) client.detach(channel);
      term.dispose();
    };
  }, [host.config.id, session.id]);

  // A new connection has no channels: attach again and carry on, once it is known
  // which sessions there still are and whose size they have.
  useEffect(() => {
    if (host.ready) control.current?.attach();
  }, [host.clientId, host.ready]);

  // The user is looking at this session, so what it does is seen at once.
  useEffect(() => {
    if (document.hasFocus()) markSeen(session.id);
  }, [session.activityAt, session.stateAt]);

  return (
    <div class="term" aria-label={t("Terminal", "터미널")} onMouseDown={(e) => { if (e.target === e.currentTarget || e.target === frame.current) { e.preventDefault(); terminals.get(session.id)?.focus(); } }}>
      <div class="terminal-frame" ref={frame}>
        <div class="terminal-mount" ref={mount} />
      </div>
    </div>
  );
}
