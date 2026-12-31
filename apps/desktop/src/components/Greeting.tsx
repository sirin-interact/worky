// What stands in the middle where there is no conversation yet: Worky's logo,
// and under it what is to be done or waited for.

import { useEffect, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { Logo } from "./Icons.tsx";

export function Greeting({ detail }: { detail?: string }) {
  return <div class="greeting"><Logo width={84} /><h1>{t("What shall we work on?", "무슨 일을 시작해 볼까요?")}</h1>{detail && <p class="cut">{detail}</p>}</div>;
}

/** How long an agent may take to be there before somebody has to look. */
const SLOW = 6000;

/** Stands over the terminal of an agent that is about to have its conversation drawn. */
export function Opening({ name, uncover }: { name: string; uncover: () => void }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setSlow(true), SLOW);
    return () => window.clearTimeout(timer);
  }, []);
  return <div class="greeting cover"><Logo width={84} />
    <p role="status">{t(`${name} is starting…`, `${name} 시작하는 중…`)}</p>
    {slow && <div class="strip" role="alert"><span class="grow">{t("It may ask something that only the terminal shows", "터미널에서만 답할 수 있는 질문이 있을 수 있습니다")}</span>
      <button type="button" class="btn s" onClick={uncover}>{t("Show the terminal", "터미널로 보기")}</button></div>}
  </div>;
}
