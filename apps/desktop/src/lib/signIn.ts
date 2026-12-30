// What an agent says in its terminal while somebody signs in: the address to
// open, and whether it asks for a code. The window shows these two instead of
// the terminal, when it can tell them.

/** The text of what a program sent to a terminal, without what moves the cursor and colours it. */
export function plainText(output: string): string {
  return output
    // Titles and links. The address of a link is also in its text.
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "")
    // Some terminals skip blanks instead of sending them, and go to lines by their number.
    .replace(/\x1b\[(\d*)C/g, (_, n) => " ".repeat(Math.min(200, Number(n) || 1)))
    .replace(/\x1b\[[\d;]*[HfEFd]/g, "\n")
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .replace(/\x1b(?:[()*+][A-Za-z0-9]|[=>]|[@-Z\\^_])/g, "")
    .replace(/\r\n?/g, "\n")
    .replace(/[\x00-\x08\x0b-\x1f\x7f]/g, "");
}

export interface Asking {
  /** The page to sign in on, or "". */
  address: string;
  /** How often a code was asked for. More often than before means that the last one was not right. */
  codes: number;
}

export function readSignIn(output: string): Asking {
  const text = plainText(output);
  // One that has not come to its end yet could be cut short.
  const pages = [...text.matchAll(/https:\/\/[^\s"'<>]+(?=\s)/g)].map((m) => m[0].replace(/[).,;]+$/, ""));
  const address = pages.filter((url) => /oauth|authorize|login|device|\bauth\b/i.test(url)).at(-1) ?? "";
  return { address, codes: [...text.matchAll(/\b(?:paste|enter|type)\b[^\n]{0,40}\bcode\b[^\n]*[>:?]/gi)].length };
}
