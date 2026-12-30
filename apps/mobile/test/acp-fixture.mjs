import { setImmediate as tick } from 'node:timers/promises'
import { Gemini } from '../server/providers.mjs'
import { Session } from '../server/session.mjs'

// Drive the real session and provider. Only the ACP process is simulated.
export function acpSession(agent) {
  const session = new Session({ id: agent + '-draft', cwd: 'worky', agent, remote: 'remote' })
  const provider = new Gemini()
  session.driver = provider
  provider.ctx = session
  const levels = { A: ['low', 'high'], B: ['low'], C: [] }
  let model = 'A'
  let effort = 'low'
  const prompts = []
  let pending
  const options = () => [
    {
      id: 'model', category: 'model', currentValue: model,
      options: Object.keys(levels).map((value) => ({ value })),
    },
    ...(levels[model].length ? [{
      id: 'level', category: 'thought_level', currentValue: effort,
      options: levels[model].map((value) => ({ value })),
    }] : []),
  ]
  provider.updateOptions(options())
  provider.rpc = {
    async ask(method, params) {
      if (method === 'session/prompt') {
        prompts.push([model, effort, params.prompt[0].text])
        pending = Promise.withResolvers()
        return pending.promise
      }
      if (method !== 'session/set_config_option') throw Error(method)
      if (params.configId === 'model') {
        model = params.value
        effort = levels[model][0] || ''
      } else effort = params.value
      return { configOptions: options() }
    },
  }
  async function finish() {
    pending.resolve({ stopReason: 'end_turn' })
    await tick()
  }
  return { session, provider, prompts, levels, finish }
}
