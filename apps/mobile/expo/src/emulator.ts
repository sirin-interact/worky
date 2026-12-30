// xterm checks these browser properties at module load. Native Hermes only
// supplies navigator.product. Keep the parser lazy so chat never depends on it.
export function createTerminal(cols: number, rows: number) {
  const nav = globalThis.navigator
  if (nav) {
    for (const prop of ['platform', 'userAgent'] as const)
      if (typeof nav[prop] !== 'string')
        Object.defineProperty(nav, prop, { value: 'ReactNative', configurable: true })
  }
  const { Terminal } = require('@xterm/headless') as typeof import('@xterm/headless')
  return new Terminal({ cols, rows, scrollback: 4000, allowProposedApi: true })
}
