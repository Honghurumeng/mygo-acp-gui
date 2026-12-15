/**
 * Minimal multi-session ACP agent for the shared-process tests.
 *   node scripts/fake-shared-agent.mjs
 *
 * Unlike scripts/fake-agent.mjs this one keeps per-session state, so it can
 * prove that one process serves several conversations concurrently:
 *   - session/new creates an independent session with its own model
 *   - session/prompt streams text that includes the session id
 *   - /slow    streams slowly and honours session/cancel for that session only
 *   - /permission requests permission for the calling session
 *   - session/close only closes the named session
 */
import readline from 'node:readline';

const MODELS = ['demo/alpha', 'demo/beta'];
const sessions = new Map();
const active = new Map();
let counter = 0;

process.stderr.write('fake-shared-agent ready\n');

const rl = readline.createInterface({ input: process.stdin });
const send = (message) => process.stdout.write(JSON.stringify(message) + '\n');
const reply = (id, result) => send({ jsonrpc: '2.0', id, result });
const fail = (id, code, message) => send({ jsonrpc: '2.0', id, error: { code, message } });

function sessionState(id) {
  const state = sessions.get(id);
  return {
    sessionId: id,
    configOptions: [
      {
        id: 'model',
        name: 'Model',
        category: 'model',
        type: 'select',
        currentValue: state.model,
        options: MODELS.map((model) => ({ value: model, name: model })),
      },
    ],
  };
}

function update(sessionId, payload) {
  send({
    jsonrpc: '2.0',
    method: 'session/update',
    params: { sessionId, update: payload },
  });
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function requestPermission(id, sessionId) {
  update(sessionId, {
    sessionUpdate: 'tool_call',
    toolCallId: 'tool-1',
    title: 'Run fake tool',
    kind: 'execute',
    status: 'pending',
  });
  return new Promise((resolve) => {
    send({
      jsonrpc: '2.0',
      id: `perm-${id}`,
      method: 'session/request_permission',
      params: {
        sessionId,
        toolCall: { toolCallId: 'tool-1', title: 'Run fake tool', kind: 'execute' },
        options: [{ optionId: 'allow', name: 'Allow', kind: 'allow_once' }],
      },
    });
    pendingPermission = resolve;
  });
}
let pendingPermission = null;

function createSession(id) {
  sessions.set(id, { model: MODELS[0] });
}

async function runPrompt(id, params, text) {
  const sessionId = params.sessionId;
  const token = { cancelled: false };
  active.set(sessionId, token);
  const slow = text.includes('/slow');
  const wantsPermission = text.includes('/permission');
  let permission = 'allow';
  if (wantsPermission) {
    permission = await requestPermission(id, sessionId);
  }
  const chunks = slow ? 12 : 3;
  for (let i = 0; i < chunks; i += 1) {
    if (token.cancelled) {
      active.delete(sessionId);
      reply(id, { stopReason: 'cancelled' });
      return;
    }
    update(sessionId, {
      sessionUpdate: 'agent_message_chunk',
      content: {
        type: 'text',
        text: `${sessionId}|${text}|${permission}|${i}\n`,
      },
    });
    if (slow) await sleep(120);
  }
  active.delete(sessionId);
  reply(id, { stopReason: 'end_turn', usage: { inputTokens: 10, outputTokens: 5 } });
}

rl.on('line', async (line) => {
  const message = JSON.parse(line);
  const { id, method, params } = message;

  if (method === undefined) {
    // Permission (or other client) response.
    if (pendingPermission) {
      pendingPermission(params?.result?.optionId ?? 'reject');
      pendingPermission = null;
    }
    return;
  }

  switch (method) {
    case 'initialize':
      reply(id, {
        protocolVersion: 1,
        agentInfo: { name: 'fake-shared-agent', version: '0.0.1' },
        authMethods: [],
        agentCapabilities: {
          loadSession: true,
          promptCapabilities: { image: true, embeddedContext: true },
          sessionCapabilities: { close: {}, list: {} },
        },
      });
      return;
    case 'session/new': {
      counter += 1;
      const sessionId = `shared-${counter}`;
      createSession(sessionId);
      reply(id, sessionState(sessionId));
      update(sessionId, {
        sessionUpdate: 'available_commands_update',
        availableCommands: [{ name: 'echo', description: 'echo text' }],
      });
      return;
    }
    case 'session/load': {
      const sessionId = params.sessionId;
      if (!sessions.has(sessionId)) createSession(sessionId);
      // IDs starting with many- replay more updates than the capped orphan
      // buffer, all before the session/load response like OpenCode does.
      if (sessionId.startsWith('many-')) {
        for (let i = 0; i < 300; i += 1) {
          update(sessionId, {
            sessionUpdate: 'agent_message_chunk',
            content: { type: 'text', text: `step-${i};` },
          });
        }
      }
      update(sessionId, {
        sessionUpdate: 'user_message_chunk',
        content: { type: 'text', text: 'history question' },
      });
      update(sessionId, {
        sessionUpdate: 'agent_message_chunk',
        content: { type: 'text', text: 'history answer' },
      });
      reply(id, sessionState(sessionId));
      return;
    }
    case 'session/prompt': {
      const sessionId = params.sessionId;
      if (!sessions.has(sessionId)) {
        fail(id, -32602, `unknown session: ${sessionId}`);
        return;
      }
      if (active.has(sessionId)) {
        fail(id, -32603, `Session already has an active ACP prompt: ${sessionId}`);
        return;
      }
      const text = (params.prompt ?? [])
        .filter((block) => block.type === 'text')
        .map((block) => block.text)
        .join('\n');
      runPrompt(id, params, text);
      return;
    }
    case 'session/cancel': {
      const token = active.get(params.sessionId);
      if (token) token.cancelled = true;
      if (pendingPermission) {
        pendingPermission('cancelled');
        pendingPermission = null;
      }
      return;
    }
    case 'session/close': {
      const sessionId = params.sessionId;
      const token = active.get(sessionId);
      if (token) token.cancelled = true;
      active.delete(sessionId);
      sessions.delete(sessionId);
      reply(id, {});
      return;
    }
    case 'session/set_config_option': {
      const state = sessions.get(params.sessionId);
      if (!state) {
        fail(id, -32602, `unknown session: ${params.sessionId}`);
        return;
      }
      if (params.configId !== 'model' || !MODELS.includes(params.value)) {
        fail(id, -32602, `unknown model: ${params.value}`);
        return;
      }
      state.model = params.value;
      reply(id, sessionState(params.sessionId));
      return;
    }
    case 'session/set_mode':
      reply(id, {});
      return;
    case 'session/list':
      reply(id, { sessions: [] });
      return;
    default:
      fail(id, -32601, `method not found: ${method}`);
  }
});
