import { invoke, isTauri } from "@tauri-apps/api/core";
import { useEffect, useRef, useState } from "preact/hooks";
import { projects } from "../lib/store.ts";
import { messageFor } from "../lib/validation.ts";
import { Frame } from "./Form.tsx";
import "../styles/mobile.css";

type Status = {
  enabled: boolean;
  host: string;
  roots: string[];
  lan: string[];
  relay: string;
  online: boolean;
  error?: string;
  failure?: string;
  offer?: { link: string; qr: string; expires: number };
  devices: { id: string; name: string; seen?: number; created: number }[];
};

export function MobileDialog() {
  const local = projects.value.local ?? [];
  const [state, set] = useState<Status>();
  const [busy, wait] = useState(false);
  const [error, fail] = useState("");
  const [selected, select] = useState<string[]>();
  const [relay, changeRelay] = useState<string>();
  const [secret, changeSecret] = useState("");
  const [copied, copy] = useState(false);
  const [remove, confirm] = useState("");
  const active = useRef(false);
  const enabled = !!state?.enabled;
  const roots = selected ?? (state?.roots.length ? state.roots : local.map((p) => p.path));
  const seconds = Math.max(0, Math.ceil(((state?.offer?.expires ?? 0) - Date.now()) / 1000));
  const run = async (op: string, params: Record<string, unknown> = {}) => {
    if (active.current && op === "status") return;
    const write = op !== "status";
    if (write) {
      active.current = true;
      wait(true);
      fail("");
      copy(false);
    }
    try {
      if (!isTauri()) throw Error("Worky 데스크톱 앱에서 모바일 연결을 열어 주세요.");
      const result = await invoke<Status>("mobile_command", { command: { op, ...params } });
      if (result.failure) throw Error(result.failure);
      set(result);
      if (op === "relay") {
        changeSecret("");
        changeRelay(undefined);
      }
      if (write) confirm("");
    } catch (e) {
      fail(messageFor(e));
    } finally {
      if (write) {
        wait(false);
        active.current = false;
      }
    }
  };
  useEffect(() => {
    void run("status");
    const timer = window.setInterval(() => void run("status"), 1500);
    return () => clearInterval(timer);
  }, []);
  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(state!.offer!.link);
      copy(true);
    } catch {
      fail("클립보드 권한을 확인하거나 QR을 스캔하세요.");
    }
  };
  const toggle = () => void (enabled ? run("disable") : run("enable", { roots }));
  return (
    <Frame title="모바일 연결" width={460} closes busy={busy}>
      <div class="phone-dialog">
        {state && (
          <>
            <div class="phone-row">
              <div>
                <strong>{state.host}</strong>
                <div class="phone-note">
                  {enabled
                    ? [
                        state.lan.length ? "로컬 연결 켜짐" : "로컬 주소 없음",
                        state.relay && (state.online ? "Relay 연결됨" : "Relay 연결 중"),
                      ]
                        .filter(Boolean)
                        .join(" · ")
                    : "모바일 연결 꺼짐"}
                </div>
              </div>
              <button
                type="button"
                class="phone-switch"
                role="switch"
                aria-label="모바일 연결"
                aria-checked={enabled}
                disabled={busy || (!enabled && !roots.length)}
                onClick={toggle}
              >
                <span />
              </button>
            </div>
            {!enabled && (
              <section>
                <strong>휴대폰에서 열 프로젝트</strong>
                {!local.length && !roots.length && <p class="phone-note">로컬 프로젝트를 먼저 추가하세요.</p>}
                {Array.from(new Set([...local.map((p) => p.path), ...roots])).map((path) => (
                  <label key={path} class="phone-check" title={path}>
                    <input
                      type="checkbox"
                      checked={roots.includes(path)}
                      onChange={() =>
                        select(roots.includes(path) ? roots.filter((i) => i !== path) : [...roots, path])
                      }
                    />
                    {local.find((p) => p.path === path)?.name ?? path}
                  </label>
                ))}
                <p class="phone-note">
                  연결된 기기는 이 PC의 사용자 권한으로 명령을 실행할 수 있어요. 프로젝트 선택은 접근 권한을
                  제한하지 않아요.
                </p>
              </section>
            )}
            {enabled && (
              <div class="phone-pair">
                {state.offer && seconds ? (
                  <>
                    <img width="220" height="220" src={state.offer.qr} alt="Worky 기기 등록 QR 코드" />
                    <strong>휴대폰에서 Worky로 QR 코드를 스캔하세요</strong>
                    <span class="phone-note">
                      한 번만 사용 가능 · {Math.floor(seconds / 60)}분 {seconds % 60}초 남음
                    </span>
                    <div class="phone-row">
                      <button type="button" class="btn s" onClick={copyLink}>
                        {copied ? "복사했어요" : "연결 링크 복사"}
                      </button>
                      <button type="button" class="btn s quiet" disabled={busy} onClick={() => run("cancel")}>
                        링크 폐기
                      </button>
                    </div>
                  </>
                ) : (
                  <>
                    <button type="button" class="btn s main" disabled={busy} onClick={() => run("issue")}>
                      기기 추가 · QR 코드 표시
                    </button>
                    <span class="phone-note">본인 기기에서만 스캔하세요. QR과 링크는 5분 후 만료돼요.</span>
                  </>
                )}
              </div>
            )}
            <section>
              <strong>등록된 기기 · {state.devices.length}</strong>
              {!state.devices.length && <p class="phone-note">등록된 휴대폰이 없어요.</p>}
              {state.devices.map((d) => (
                <div class="phone-row" key={d.id}>
                  <div>
                    {d.name}
                    <div class="phone-note">
                      {d.seen && Date.now() - d.seen < 15000
                        ? "최근 연결됨"
                        : new Date(d.created).toLocaleString("ko-KR") + " 등록"}
                    </div>
                  </div>
                  {remove === d.id ? (
                    <div class="phone-row">
                      <button type="button" class="btn s quiet" onClick={() => confirm("")}>
                        취소
                      </button>
                      <button type="button" class="btn s del" disabled={busy} onClick={() => run("revoke", { id: d.id })}>
                        권한 해제
                      </button>
                    </div>
                  ) : (
                    <button type="button" class="btn s quiet" onClick={() => confirm(d.id)}>
                      해제
                    </button>
                  )}
                </div>
              ))}
            </section>
            <details>
              <summary>외부 네트워크 · Relay {state.relay ? "설정됨" : "꺼짐"}</summary>
              <p class="phone-note">
                직접 운영하는 Worky Relay를 등록하면 외부에서도 연결돼요. 변경 후 같은 Wi-Fi에서 앱을 열면 새
                주소가 저장돼요.
              </p>
              <label class="field">
                <span class="label">서버 도메인</span>
                <input
                  class="box"
                  type="text"
                  value={relay ?? state.relay}
                  placeholder="relay.example.com"
                  onInput={(e) => changeRelay(e.currentTarget.value)}
                />
              </label>
              <label class="field">
                <span class="label">Relay 등록 키</span>
                <input
                  class="box"
                  type="password"
                  autoComplete="off"
                  value={secret}
                  onInput={(e) => changeSecret(e.currentTarget.value.trim())}
                />
              </label>
              <div class="phone-row">
                {state.relay && (
                  <button type="button" class="btn s quiet" disabled={busy} onClick={() => run("relay", { relay: "" })}>
                    Relay 끄기
                  </button>
                )}
                <button
                  type="button"
                  class="btn s"
                  disabled={busy || !(relay ?? state.relay) || !secret}
                  onClick={() => run("relay", { relay: relay ?? state.relay, secret })}
                >
                  저장
                </button>
              </div>
            </details>
          </>
        )}
        {!state && !error && <p class="phone-note">연결 상태 확인 중…</p>}
        {(error || state?.error) && (
          <div role="alert" class="wrong">
            {error || state?.error}
          </div>
        )}
      </div>
    </Frame>
  );
}
