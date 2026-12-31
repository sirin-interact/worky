import { useEffect, useRef, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { report } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { Icon } from "./Icons.tsx";

/** Copies a text, or one that has to be read first, and says so for a moment. */
export function CopyButton({ text, name }: { text: string | (() => Promise<string>); name?: string }) {
  const [done, setDone] = useState(false);
  const timer = useRef(0);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(typeof text === "string" ? text : await text());
      setDone(true);
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => setDone(false), 1500);
    } catch (error) {
      report(error);
    }
  };
  const label = done ? t("Copied", "복사됨") : t("Copy", "복사");
  return <button type="button" class={classes("ib s", name)} aria-label={label} title={label} onClick={() => void copy()}><Icon name={done ? "check" : "copy"} size={14} /></button>;
}
