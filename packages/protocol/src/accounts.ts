// The logins of the agents. See ../README.md for the meaning of each message.
// The Go side is daemon/internal/protocol/accounts.go. Change both together.

import type { RateWindow, Session } from "./messages.ts";

type Empty = Record<string, never>;

/** The programs that can be signed in to several accounts side by side. */
export type Agent = "claude" | "codex";

export interface Account {
  id: string;
  agent: Agent;
  /** What the user called it, or "". */
  name: string;
  /** The login the agent has outside Worky too. Its id is the agent's name. */
  own: boolean;
  /** "unknown" until the agent has been asked, and when it gave no answer. */
  state: "signed_in" | "signed_out" | "unknown";
  /** What the agent says about the account, each "" when it does not. */
  email: string;
  organization: string;
  plan: string;
  /** Command of the session that signs in to the account. */
  signIn: string[];
}

export interface AccountList {
  accounts: Account[];
  /** Ids of the accounts that sessions get which name none, by agent. */
  defaults: Record<string, string>;
  /** The same for single projects, by their id. */
  projects: Record<string, Record<string, string>>;
}

/** How much of its limits an account has used. */
export interface AccountUsage {
  /** The limit for some hours. */
  primary: RateWindow | null;
  /** The limit for the week. */
  secondary: RateWindow | null;
  /** When that was so, or null when nothing is known. RFC 3339, UTC. */
  at: string | null;
}

export interface AccountMethods {
  "account.list": { params: { check?: boolean }; result: AccountList };
  "account.add": { params: { agent: Agent; name?: string }; result: { account: Account } };
  "account.rename": { params: { accountId: string; name: string }; result: Empty };
  "account.remove": { params: { accountId: string; force?: boolean }; result: Empty };
  "account.setDefault": { params: { agent: Agent; accountId?: string; projectId?: string }; result: Empty };
  "account.usage": { params: { accountId: string }; result: AccountUsage };
  "session.move": { params: { sessionId: string; account: string; force?: boolean; expectedAccount?: string; expectedConversation?: string }; result: { session: Session } };
}
