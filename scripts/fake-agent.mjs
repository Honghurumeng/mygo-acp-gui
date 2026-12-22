/**
 * 极简假 ACP agent，用于在没有 pi 的环境里调试 ACP 客户端与 UI。
 *   node scripts/fake-agent.mjs
 *
 * 支持的测试指令（写在 prompt 文本里）：
 *   /slow         每块间隔更久，便于测试 Stop / session/cancel
 *   /permission   先发一个 tool_call，再请求权限
 *   /question     以 Command Code 的 ask_user_question 形状请求选择
 *   /agy-question 以 Antigravity 的 ask_question 形状发出 elicitation/create
 *   /agy-question-multi  同上，但一次包含单选和多选两道题
 *   /thought      先流一段 agent_thought_chunk
 *   /mcp          回复最近一次 session/new 收到的 MCP server 数
 *   /image        回复收到的图片内容块数量
 *   /file         回复收到的 resource_link / resource 内容块数量
 *   /turnusage    不发 usage_update，只在 prompt 结果里返回 usage
 *   /sessionusage 发带 piAcp.sessionTokens 的权威 session usage，同时返回 prompt usage
 *   /tinyusage    发一个小于 1% 的 usage_update
 *   /notice       先发 startup / auto_retry 状态块，再正常回复
 *   /empty        不发任何内容，以 end_turn 结束（用于空回复告警测试）
 *   /subagent     声明并流式输出一个子代理子会话
 *   /subagent /permission  在子代理会话里请求权限
 *   /live-subagent  父回合先结束，再用 OpenCode 的 child_update 通道
 *                   报告子代理文本、工具与状态（用于计时/待处理测试）
 *
 * 环境变量：
 *   FAKE_AGENT_CHILD_PID_FILE  启动一个子进程并把 pid 写入该文件，
 *                              用于验证关闭时会杀掉整个进程组。
 *   FAKE_AGENT_NO_SESSION      让 session/new 返回 -32000，模拟需要登录的 agent。
 *   FAKE_AGENT_AUTH_LOG        把 authenticate 的 methodId 追加到该文件。
 *   FAKE_AGENT_AUTH_FAIL       让 authenticate 返回 -32602，模拟不支持的认证方式。
 */
import { spawn } from 'node:child_process';
import { appendFileSync, writeFileSync } from 'node:fs';
import readline from 'node:readline';

const MODELS = ['demo/small', 'demo/large', 'demo/reasoning'];
const THINKING = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh'];
// Different models expose different reasoning levels, like real agents.
const MODEL_THINKING = {
  'demo/small': ['low', 'medium', 'high'],
  'demo/large': THINKING,
  'demo/reasoning': ['low', 'high', 'xhigh'],
};
const MODES = [
  { id: 'default', name: 'Standard', description: 'Ask before tools.' },
  { id: 'plan', name: 'Plan', description: 'Plan only.' },
];

const HISTORY_IMAGE = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=';

let currentModel = 'demo/small';
let currentThinking = 'medium';
let currentMode = 'default';
const thinkingLevels = () => MODEL_THINKING[currentModel] ?? THINKING;
const clampThinking = () => {
  const levels = thinkingLevels();
  if (!levels.includes(currentThinking)) currentThinking = levels.includes('medium') ? 'medium' : levels[0];
};
let sessionCounter = 0;
let subagentCounter = 0;
let lastSessionId = 'fake-session';
let lastMCPServers = [];
let clientSupportsSubagents = false;
let clientSupportsChildUpdates = false;
let clientSupportsElicitation = false;

const state = {
  get modes() {
    return { currentModeId: currentMode, availableModes: MODES };
  },
  get models() {
    return {
      availableModels: MODELS.map((id) => ({ modelId: id, name: id, description: null })),
      currentModelId: currentModel,
    };
  },
  configOptions: () => [
    {
      type: 'select',
      id: 'model',
      category: 'model',
      name: 'Model',
      currentValue: currentModel,
      options: MODELS.map((id) => ({ value: id, name: `demo/${id.split('/')[1]}`, description: null })),
    },
    {
      type: 'select',
      id: 'thought_level',
      category: 'thought_level',
      name: 'Thinking',
      currentValue: currentThinking,
      options: thinkingLevels().map((v) => ({ value: v, name: v, description: null })),
    },
  ],
};

const send = (payload) => {
  try {
    process.stdout.write(`${JSON.stringify(payload)}\n`);
  } catch {
    // The client closed the pipe; nothing left to tell.
  }
};

if (process.env.FAKE_AGENT_CHILD_PID_FILE) {
  const child = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], {
    stdio: 'ignore',
  });
  child.unref();
  writeFileSync(process.env.FAKE_AGENT_CHILD_PID_FILE, String(child.pid));
}

process.stdout.on('error', () => process.exit(0));

process.stderr.write('fake-agent ready\n');

let active = null;
let nextPermissionId = 100_000;
const pendingPermissions = new Map();

// pi records one user message entry per prompt and pi-acp reports its id, so
// the fake agent does the same: entryIds[sessionId] is the ordered list of
// prompts that session recorded. A fork copies the entries before the fork
// point into the new session, which is what makes `piAcp/session/fork` here
// behave like pi's.
const sessionEntries = new Map();
let entryCounter = 0;

function entriesOf(sessionId) {
  if (!sessionEntries.has(sessionId)) sessionEntries.set(sessionId, []);
  return sessionEntries.get(sessionId);
}

function newFakeSessionId() {
  sessionCounter += 1;
  return `fake-session-${sessionCounter}`;
}

function sendUpdate(params) {
  send({ jsonrpc: '2.0', method: 'session/update', params });
}

function sendChildUpdate(params) {
  send({ jsonrpc: '2.0', method: 'opencode/session/child_update', params });
}

function sessionState(extra = {}) {
  return {
    configOptions: state.configOptions(),
    models: state.models,
    modes: state.modes,
    ...extra,
  };
}

function publishCommands(sessionId) {
  sendUpdate({
    sessionId,
    update: {
      sessionUpdate: 'available_commands_update',
      availableCommands: [
        { name: 'compact', description: 'Summarize the conversation', input: null },
        { name: 'plan', description: 'Plan before acting', input: { hint: 'arguments' } },
      ],
    },
  });
}

function finishTurn(turn, reason = 'end_turn', usage = null) {
  if (!turn || turn.finished) return;
  turn.finished = true;
  if (turn.timer) clearTimeout(turn.timer);
  if (active === turn) active = null;
  const result = { stopReason: reason };
  if (usage) result.usage = usage;
  // The user message this prompt appended, named the way pi-acp names it on
  // the prompt result. The client keeps it as the turn's fork point.
  if (turn.userEntryId) result._meta = { piAcp: { entryId: turn.userEntryId } };
  send({ jsonrpc: '2.0', id: turn.id, result });
}

function sendChunk(turn, text, meta = null) {
  const update = {
    sessionUpdate: 'agent_message_chunk',
    content: { type: 'text', text },
  };
  if (meta) update._meta = meta;
  sendUpdate({ sessionId: turn.sessionId, update });
}

function sendSubagentChunk(childSessionId, text) {
  sendUpdate({
    sessionId: childSessionId,
    update: {
      sessionUpdate: 'agent_message_chunk',
      content: { type: 'text', text },
    },
  });
}

function finishSubagent(turn, childSessionId) {
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'subagent_update',
      sessionId: childSessionId,
      state: { state: 'idle', stopReason: 'end_turn' },
    },
  });
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'tool_call_update',
      toolCallId: `spawn-${childSessionId}`,
      status: 'completed',
    },
  });
  sendChunk(turn, 'Parent received the subagent result.');
  finishTurn(turn, 'end_turn');
}

function startSubagent(turn, withPermission) {
  if (!clientSupportsSubagents) {
    sendChunk(turn, 'subagents disabled');
    finishTurn(turn);
    return;
  }
  subagentCounter += 1;
  const childSessionId = `fake-subagent-${subagentCounter}`;
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'tool_call',
      toolCallId: `spawn-${childSessionId}`,
      title: 'Spawn researcher subagent',
      kind: 'other',
      status: 'in_progress',
      rawInput: { task: 'Inspect the workspace' },
    },
  });
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'subagent_update',
      sessionId: childSessionId,
      title: 'Researcher',
      description: 'Inspects the workspace',
      cwd: process.cwd(),
      capabilities: { cancel: {} },
      state: { state: 'running' },
    },
  });
  const outgoingMessageId = `task-${childSessionId}`;
  const incomingMessageId = `incoming-${childSessionId}`;
  const task = 'Inspect the requested workspace.';
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'session_message',
      messageId: outgoingMessageId,
      senderSessionId: turn.sessionId,
      recipientSessionId: childSessionId,
      content: [{ type: 'text', text: task }],
    },
  });
  sendUpdate({
    sessionId: childSessionId,
    update: {
      sessionUpdate: 'session_message',
      messageId: incomingMessageId,
      senderSessionId: turn.sessionId,
      recipientSessionId: childSessionId,
      senderMessageId: outgoingMessageId,
      content: [{ type: 'text', text: task }],
    },
  });
  sendUpdate({
    sessionId: childSessionId,
    update: {
      sessionUpdate: 'agent_thought_chunk',
      content: { type: 'text', text: 'I will inspect the files first.' },
    },
  });
  sendUpdate({
    sessionId: childSessionId,
    update: {
      sessionUpdate: 'tool_call',
      toolCallId: `read-${childSessionId}`,
      title: 'Read workspace files',
      kind: 'read',
      status: 'completed',
      rawOutput: { files: ['README.md'] },
    },
  });
  if (!withPermission) {
    sendSubagentChunk(childSessionId, 'Subagent found the relevant files.');
    finishSubagent(turn, childSessionId);
    return;
  }

  const permissionId = nextPermissionId++;
  sendUpdate({
    sessionId: childSessionId,
    update: {
      sessionUpdate: 'tool_call',
      toolCallId: `child-tool-${permissionId}`,
      title: 'Subagent needs approval',
      kind: 'execute',
      status: 'pending',
      rawInput: { command: 'echo subagent' },
    },
  });
  pendingPermissions.set(permissionId, (result) => {
    const outcome = result?.outcome ?? {};
    const selected = outcome.outcome === 'selected' ? outcome.optionId : 'cancelled';
    sendUpdate({
      sessionId: childSessionId,
      update: {
        sessionUpdate: 'tool_call_update',
        toolCallId: `child-tool-${permissionId}`,
        status: selected.startsWith('allow') ? 'completed' : 'failed',
      },
    });
    if (selected.startsWith('allow')) {
      sendSubagentChunk(childSessionId, 'Subagent permission granted.');
      finishSubagent(turn, childSessionId);
    } else if (outcome.outcome === 'cancelled') {
      finishTurn(turn, 'cancelled');
    } else {
      sendSubagentChunk(childSessionId, 'Subagent permission denied.');
      finishSubagent(turn, childSessionId);
    }
  });
  send({
    jsonrpc: '2.0',
    id: permissionId,
    method: 'session/request_permission',
    params: {
      sessionId: childSessionId,
      toolCall: {
        toolCallId: `child-tool-${permissionId}`,
        title: 'Subagent needs approval',
        kind: 'execute',
        status: 'pending',
        rawInput: { command: 'echo subagent', description: 'Let the subagent run a command' },
      },
      options: [
        { optionId: 'allow-once', name: 'Allow once', kind: 'allow_once' },
        { optionId: 'reject-once', name: 'Reject', kind: 'reject_once' },
      ],
    },
  });
}

// startLiveSubagent mimics OpenCode: the parent prompt ends first, then the
// child reports its own text, tools and lifecycle on the private child channel.
function startLiveSubagent(turn) {
  if (!clientSupportsChildUpdates) {
    sendChunk(turn, 'child updates disabled');
    finishTurn(turn);
    return;
  }
  subagentCounter += 1;
  const childSessionId = `fake-live-${subagentCounter}`;
  const child = {
    rootSessionId: turn.sessionId,
    childSessionId,
    parentSessionId: turn.sessionId,
    depth: 1,
    title: 'Live researcher',
  };
  const spawnId = `spawn-${childSessionId}`;
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'tool_call',
      toolCallId: spawnId,
      title: 'Spawn live subagent',
      kind: 'other',
      status: 'pending',
      rawInput: { task: 'Inspect the workspace slowly' },
    },
  });
  sendChildUpdate({ ...child, type: 'status', status: 'created' });
  sendUpdate({
    sessionId: turn.sessionId,
    update: { sessionUpdate: 'tool_call_update', toolCallId: spawnId, status: 'completed' },
  });
  sendChunk(turn, 'Launched a background subagent.');
  finishTurn(turn, 'end_turn');

  setTimeout(() => {
    sendChildUpdate({ ...child, type: 'status', status: 'running' });
    sendChildUpdate({
      ...child,
      type: 'update',
      update: {
        sessionUpdate: 'agent_thought_chunk',
        messageId: `${childSessionId}-m1:reasoning:0`,
        content: { type: 'text', text: 'Checking the workspace first.' },
      },
    });
    sendChildUpdate({
      ...child,
      type: 'update',
      update: {
        sessionUpdate: 'tool_call',
        toolCallId: `${childSessionId}:call_1`,
        title: 'Live researcher: shell',
        kind: 'execute',
        status: 'pending',
        rawInput: { command: 'echo live' },
      },
    });
    sendChildUpdate({
      ...child,
      type: 'update',
      update: {
        sessionUpdate: 'agent_message_chunk',
        messageId: `${childSessionId}-m1`,
        content: { type: 'text', text: 'The live subagent is still working.' },
      },
    });
  }, 250);

  setTimeout(() => {
    sendChildUpdate({
      ...child,
      type: 'update',
      update: {
        sessionUpdate: 'tool_call_update',
        toolCallId: `${childSessionId}:call_1`,
        status: 'completed',
        content: [{ type: 'content', content: { type: 'text', text: 'live\n' } }],
      },
    });
    sendChildUpdate({
      ...child,
      type: 'update',
      update: {
        sessionUpdate: 'agent_message_chunk',
        messageId: `${childSessionId}-m2`,
        content: { type: 'text', text: 'Live subagent finished.' },
      },
    });
    sendChildUpdate({ ...child, type: 'status', status: 'completed' });
    // The parent gets the child result as a new, unprompted message and then
    // starts its own reaction, which OpenCode has no end marker for yet.
    setTimeout(() => {
      sendUpdate({
        sessionId: turn.sessionId,
        update: {
          sessionUpdate: 'agent_message_chunk',
          messageId: `parent-result-${childSessionId}`,
          content: { type: 'text', text: 'Background result received. ' },
        },
      });
    }, 120);
    setTimeout(() => {
      sendUpdate({
        sessionId: turn.sessionId,
        update: {
          sessionUpdate: 'agent_message_chunk',
          messageId: `parent-result-${childSessionId}`,
          content: { type: 'text', text: 'Summary written.' },
        },
      });
    }, 260);
  }, 600);
}

function requestPermission(turn) {
  const permissionId = nextPermissionId++;
  const toolCallId = `tool-${permissionId}`;
  sendUpdate({
    sessionId: turn.sessionId,
    update: {
      sessionUpdate: 'tool_call',
      toolCallId,
      title: 'Fake tool needs approval',
      kind: 'execute',
      status: 'pending',
      rawInput: { command: 'echo fake' },
    },
  });
  pendingPermissions.set(permissionId, (result) => {
    const outcome = result?.outcome ?? {};
    const selected = outcome.outcome === 'selected' ? outcome.optionId : 'cancelled';
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'tool_call_update',
        toolCallId,
        status: selected.startsWith('allow') ? 'completed' : 'failed',
      },
    });
    if (selected === 'allow-always') {
      sendChunk(turn, 'permission granted always');
      finishTurn(turn);
    } else if (selected.startsWith('allow')) {
      sendChunk(turn, 'permission granted');
      finishTurn(turn);
    } else if (outcome.outcome === 'cancelled') {
      finishTurn(turn, 'cancelled');
    } else {
      sendChunk(turn, 'permission denied');
      finishTurn(turn);
    }
  });
  send({
    jsonrpc: '2.0',
    id: permissionId,
    method: 'session/request_permission',
    params: {
      sessionId: turn.sessionId,
      toolCall: {
        toolCallId,
        title: 'Fake tool needs approval',
        kind: 'execute',
        status: 'pending',
        rawInput: { command: 'echo fake', description: 'Echo a fake tool command' },
      },
      options: [
        { optionId: 'allow-once', name: 'Allow once', kind: 'allow_once' },
        { optionId: 'allow-always', name: 'Allow always', kind: 'allow_always' },
        { optionId: 'reject-once', name: 'Reject', kind: 'reject_once' },
      ],
    },
  });
}

function requestQuestion(turn) {
  const permissionId = nextPermissionId++;
  const toolCallId = `question-${permissionId}`;
  const options = [
    {
      label: 'Retry with the local patch',
      description:
        'Patch the globally installed CLI and restart the app to verify the change, then keep the patch in sync with every Command Code upgrade.',
    },
    {
      label: 'Update the design doc only',
      description: 'Write the decision down and leave the code untouched.',
    },
    {
      label: 'Leave it as it is',
      description: 'Keep the current behavior and revisit this later.',
    },
  ];
  const toolCall = {
    toolCallId,
    title: 'Approach: Patch the CLI now?',
    kind: 'other',
    status: 'pending',
    rawInput: { question: 'Patch the CLI now?', options: options.map((option) => option.label) },
  };
  sendUpdate({
    sessionId: turn.sessionId,
    update: { sessionUpdate: 'tool_call', ...toolCall },
  });
  pendingPermissions.set(permissionId, (result) => {
    const outcome = result?.outcome ?? {};
    const selected = outcome.outcome === 'selected' ? outcome.optionId : 'cancelled';
    const index = Number(/^option_(\d+)$/.exec(selected)?.[1]);
    const label = options[index]?.label;
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'tool_call_update',
        toolCallId,
        status: label ? 'completed' : 'failed',
      },
    });
    if (label) {
      sendChunk(turn, `answer: ${label}`);
    } else {
      sendChunk(turn, 'Question skipped');
    }
    finishTurn(turn, 'end_turn');
  });
  send({
    jsonrpc: '2.0',
    id: permissionId,
    method: 'session/request_permission',
    params: {
      sessionId: turn.sessionId,
      toolCall,
      options: options.map((option, index) => ({
        optionId: `option_${index}`,
        name: `${option.label}: ${option.description}`,
        kind: 'allow_once',
      })),
    },
  });
}

// requestElicitationQuestion mimics Antigravity's ask_question tool: a
// tool_call announces the questions, then elicitation/create supplies the
// form schema (q1 options plus a q1_other free-text field).
function requestElicitationQuestion(turn, multi) {
  if (!clientSupportsElicitation) {
    sendChunk(turn, 'elicitation unsupported');
    finishTurn(turn, 'end_turn');
    return;
  }
  const permissionId = nextPermissionId++;
  const toolCallId = `question-${permissionId}`;
  const questions = [
    {
      question: 'Which database should we use?',
      options: ['(Recommended) PostgreSQL', 'SQLite', 'MySQL'],
      is_multi_select: false,
    },
  ];
  if (multi) {
    questions.push({
      question: 'Which features do you need?',
      options: ['Auth', 'Search', 'Cache'],
      is_multi_select: true,
    });
  }
  const toolCall = {
    toolCallId,
    name: 'ask_question',
    title: 'Run ask_question',
    kind: 'other',
    status: 'in_progress',
    rawInput: { questions },
  };
  sendUpdate({
    sessionId: turn.sessionId,
    update: { sessionUpdate: 'tool_call', ...toolCall },
  });
  sendUpdate({
    sessionId: turn.sessionId,
    update: { sessionUpdate: 'tool_call_update', ...toolCall, status: 'pending' },
  });
  const properties = {};
  questions.forEach((question, index) => {
    const n = index + 1;
    const choices = question.options.map((title, optionIndex) => ({
      const: String(optionIndex + 1),
      title,
    }));
    properties[`q${n}`] = question.is_multi_select
      ? { type: 'array', title: question.question, items: { anyOf: choices } }
      : { type: 'string', title: question.question, oneOf: choices };
    properties[`q${n}_other`] = {
      type: 'string',
      title: 'Other',
      description: `Optional free-form answer to: ${question.question}`,
    };
  });
  pendingPermissions.set(permissionId, (result) => {
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'tool_call_update',
        toolCallId,
        status: 'completed',
      },
    });
    if (result?.action !== 'accept' || !result.content) {
      sendChunk(turn, 'Question skipped');
      finishTurn(turn, 'end_turn');
      return;
    }
    const content = result.content;
    const answers = questions.map((question, index) => {
      const n = index + 1;
      const value = content[`q${n}`];
      const selected = Array.isArray(value) ? value : value == null ? [] : [value];
      const labels = selected.map((choice) => {
        const title = question.options[Number(choice) - 1];
        return title ?? String(choice);
      });
      const other = String(content[`q${n}_other`] ?? '').trim();
      if (other) labels.push(other);
      return `A${n}: ${labels.length ? labels.join(', ') : 'User Skipped'}`;
    });
    sendChunk(turn, `answer: ${answers.join(' | ')}`);
    finishTurn(turn, 'end_turn');
  });
  send({
    jsonrpc: '2.0',
    id: permissionId,
    method: 'elicitation/create',
    params: {
      sessionId: turn.sessionId,
      toolCallId,
      mode: 'form',
      message: multi ? `The agent has ${questions.length} questions.` : 'The agent has a question.',
      requestedSchema: { type: 'object', properties },
    },
  });
}

function startTurn(turn, text, images = 0, mcpCount = 0, files = 0, embedded = 0) {
  if (text.includes('/empty')) {
    finishTurn(turn);
    return;
  }
  const slow = text.includes('/slow');
  const permission = text.includes('/permission');
  const permissionExit = text.includes('/permission-exit');
  const thought = text.includes('/thought');
  const plan = text.includes('/plan');
  const sessionUsage = text.includes('/sessionusage');
  const turnUsage = text.includes('/turnusage') || sessionUsage;

  sendUpdate({
    sessionId: turn.sessionId,
    update: { sessionUpdate: 'session_info_update', title: 'Fake session' },
  });
  if (sessionUsage) {
    const again = text.includes('again');
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'usage_update',
        used: 3000,
        size: 10000,
        cost: { amount: 0.003, currency: 'USD' },
        _meta: {
          piAcp: {
            sessionTokens: again
              ? { totalTokens: 8000, inputTokens: 5000, outputTokens: 400, cachedReadTokens: 2400 }
              : { totalTokens: 4400, inputTokens: 2400, outputTokens: 200, cachedReadTokens: 1800 },
          },
        },
      },
    });
  } else if (!turnUsage) {
    const tiny = text.includes('/tinyusage');
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'usage_update',
        used: tiny ? 1600 : 1200,
        size: tiny ? 1_000_000 : 10000,
        cost: { amount: 0.0012, currency: 'USD' },
      },
    });
  }
  if (plan) {
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'plan',
        entries: [
          { content: 'Inspect the request', status: 'completed', priority: 'high' },
          { content: 'Write the answer', status: 'in_progress', priority: 'medium' },
        ],
      },
    });
  }

  if (thought) {
    sendUpdate({
      sessionId: turn.sessionId,
      update: {
        sessionUpdate: 'agent_thought_chunk',
        content: { type: 'text', text: 'Let me think about that…' },
      },
    });
  }

  if (text.includes('/notice')) {
    sendChunk(turn, 'pi v9.9.9\n\n## Extensions\n- /tmp/fake-extension.ts\n', {
      piAcp: { startupInfo: true },
    });
    sendChunk(turn, 'Retrying (attempt 1/3, waiting 2s)...', {
      piAcp: { notice: { kind: 'auto_retry', level: 'warning' } },
    });
    sendChunk(turn, 'Retry finished, resuming.', {
      piAcp: { notice: { kind: 'auto_retry', level: 'info' } },
    });
  }

  if (text.includes('/exit')) {
    sendChunk(turn, 'crashing now');
    setTimeout(() => process.exit(7), 50);
    return;
  }

  // Check the longer command first: /live-subagent contains /subagent.
  if (text.includes('/live-subagent')) {
    startLiveSubagent(turn);
    return;
  }

  if (text.includes('/subagent')) {
    startSubagent(turn, text.includes('/permission'));
    return;
  }

  if (permissionExit) {
    requestPermission(turn);
    setTimeout(() => process.exit(8), 80);
    return;
  }

  if (permission) {
    requestPermission(turn);
    return;
  }

  if (text.includes('/agy-question-multi')) {
    requestElicitationQuestion(turn, true);
    return;
  }

  if (text.includes('/agy-question')) {
    requestElicitationQuestion(turn, false);
    return;
  }

  if (text.includes('/question')) {
    requestQuestion(turn);
    return;
  }

  const reply = `收到：${text}\n\n当前模型 \`${currentModel}\`，思考强度 \`${currentThinking}\`，模式 \`${currentMode}\`。\nimages=${images} files=${files} embedded=${embedded} mcp=${mcpCount}`;
  const chars = Array.from(reply);
  const chunkSize = slow ? 2 : Math.max(1, Math.ceil(chars.length / 8));
  let offset = 0;

  const tick = () => {
    if (turn.finished) return;
    if (turn.cancelled) {
      finishTurn(turn, 'cancelled');
      return;
    }
    if (offset >= chars.length) {
      finishTurn(turn, 'end_turn', turnUsage ? {
        totalTokens: 2200,
        inputTokens: 1200,
        outputTokens: 100,
        thoughtTokens: 40,
        cachedReadTokens: 900,
      } : null);
      return;
    }
    sendChunk(turn, chars.slice(offset, offset + chunkSize).join(''));
    offset += chunkSize;
    turn.timer = setTimeout(tick, slow ? 80 : 35);
  };
  tick();
}

const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  if (!line.trim()) return;
  let req;
  try {
    req = JSON.parse(line);
  } catch {
    return;
  }
  const { id, method, params } = req;

  // Response to an agent -> client request such as request_permission.
  if (!method && id !== undefined && ('result' in req || 'error' in req)) {
    const handler = pendingPermissions.get(id);
    if (handler) {
      pendingPermissions.delete(id);
      handler(req.result);
    }
    return;
  }

  switch (method) {
    case 'initialize':
      clientSupportsSubagents = params.clientCapabilities?.subagents != null;
      clientSupportsChildUpdates =
        params.clientCapabilities?._meta?.['opencode/child-session-updates'] === true;
      clientSupportsElicitation = params.clientCapabilities?.elicitation?.form != null;
      send({
        jsonrpc: '2.0',
        id,
        result: {
          protocolVersion: 1,
          agentInfo: { name: 'fake-agent', title: 'Fake ACP agent', version: '0.0.1' },
          authMethods: [
            { id: 'fake-login', name: 'Fake login', description: 'Run fake login in a terminal' },
          ],
          agentCapabilities: {
            loadSession: true,
            promptCapabilities: { audio: false, image: true, embeddedContext: true },
            mcpCapabilities: { http: true, sse: false },
            sessionCapabilities: { list: {}, close: {} },
            // Same private announcement pi-acp sends: the client shows the
            // fork button on finished turns only when it is present.
            _meta: { piAcp: { sessionControl: ['piAcp/session/fork', 'piAcp/session/clone'] } },
          },
        },
      });
      return;

    case 'authenticate': {
      if (process.env.FAKE_AGENT_AUTH_FAIL) {
        send({
          jsonrpc: '2.0',
          id,
          error: { code: -32602, message: `Unsupported auth method: ${params?.methodId}` },
        });
        return;
      }
      if (process.env.FAKE_AGENT_AUTH_LOG) {
        appendFileSync(process.env.FAKE_AGENT_AUTH_LOG, `${params?.methodId}\n`);
      }
      send({ jsonrpc: '2.0', id, result: {} });
      return;
    }

    case 'session/new': {
      if (process.env.FAKE_AGENT_NO_SESSION) {
        send({
          jsonrpc: '2.0',
          id,
          error: { code: -32000, message: 'authentication required' },
        });
        return;
      }
      sessionCounter += 1;
      lastSessionId = sessionCounter === 1 ? 'fake-session' : `fake-session-${sessionCounter}`;
      lastMCPServers = params.mcpServers ?? [];
      send({
        jsonrpc: '2.0',
        id,
        result: sessionState({ sessionId: lastSessionId }),
      });
      publishCommands(lastSessionId);
      return;
    }

    case 'session/list':
      send({
        jsonrpc: '2.0',
        id,
        result: {
          sessions: [
            {
              sessionId: 'fake-history',
              cwd: process.cwd(),
              title: 'Fake history',
              updatedAt: '2026-01-01T00:00:00Z',
            },
          ],
        },
      });
      return;

    case 'session/load': {
      lastSessionId = params.sessionId;
      // Replayed history carries entry ids the way pi-acp's session/load does,
      // so a reloaded conversation can still name its turns for a fork.
      sessionEntries.set(lastSessionId, [{ id: 'history-entry-1', text: 'Question from history' }]);
      sendUpdate({
        sessionId: lastSessionId,
        update: {
          sessionUpdate: 'user_message_chunk',
          content: { type: 'text', text: 'Question from history' },
          _meta: { piAcp: { replay: { key: 'fake-history-1' }, entryId: 'history-entry-1' } },
        },
      });
      sendUpdate({
        sessionId: lastSessionId,
        update: {
          sessionUpdate: 'user_message_chunk',
          content: { type: 'image', mimeType: 'image/png', data: HISTORY_IMAGE },
        },
      });
      sendUpdate({
        sessionId: lastSessionId,
        update: {
          sessionUpdate: 'agent_thought_chunk',
          content: { type: 'text', text: 'Reasoning from history' },
        },
      });
      sendUpdate({
        sessionId: lastSessionId,
        update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'Answer from history' } },
      });
      send({ jsonrpc: '2.0', id, result: sessionState() });
      publishCommands(lastSessionId);
      return;
    }

    case 'session/close':
      if (active) {
        finishTurn(active, 'cancelled');
      }
      send({ jsonrpc: '2.0', id, result: {} });
      return;

    case 'session/set_mode':
      if (!MODES.some((mode) => mode.id === params.modeId)) {
        send({ jsonrpc: '2.0', id, error: { code: -32602, message: `Unknown mode: ${params.modeId}` } });
        return;
      }
      currentMode = params.modeId;
      sendUpdate({
        sessionId: params.sessionId,
        update: { sessionUpdate: 'current_mode_update', currentModeId: currentMode },
      });
      send({ jsonrpc: '2.0', id, result: {} });
      return;

    case 'session/set_config_option':
      if (params.configId === 'model' && MODELS.includes(params.value)) {
        currentModel = params.value;
        clampThinking();
      } else if (params.configId === 'thought_level' && thinkingLevels().includes(params.value)) currentThinking = params.value;
      else {
        send({ jsonrpc: '2.0', id, error: { code: -32602, message: `Unknown config: ${params.configId}=${params.value}` } });
        return;
      }
      sendUpdate({
        sessionId: params.sessionId,
        update: { sessionUpdate: 'config_option_update', configOptions: state.configOptions() },
      });
      send({ jsonrpc: '2.0', id, result: { configOptions: state.configOptions() } });
      return;

    case 'session/prompt': {
      if (active) {
        finishTurn(active, 'cancelled');
      }
      const blocks = params.prompt ?? [];
      const text = blocks.filter((b) => b.type === 'text').map((b) => b.text).join('\n');
      const images = blocks.filter((b) => b.type === 'image').length;
      const files = blocks.filter((b) => b.type === 'resource_link' || b.type === 'resource').length;
      const embedded = blocks.filter((b) => b.type === 'resource').length;
      entryCounter += 1;
      const userEntry = { id: `entry-${entryCounter}`, text };
      entriesOf(params.sessionId).push(userEntry);
      const turn = {
        id,
        sessionId: params.sessionId,
        cancelled: false,
        finished: false,
        timer: null,
        userEntryId: userEntry.id,
      };
      active = turn;
      startTurn(turn, text, images, lastMCPServers.length, files, embedded);
      return;
    }

    case 'session/cancel': {
      if (!active) return;
      active.cancelled = true;
      if (active.timer) clearTimeout(active.timer);
      // A turn waiting for a permission answer is settled now. The client
      // may still answer the permission request; it is ignored.
      if (active.finished) return;
      finishTurn(active, 'cancelled');
      return;
    }

    // pi-acp's private session control: the process stays, the session file
    // behind the ACP session id changes, so the client re-keys onto the new id.
    case 'piAcp/session/fork':
    case 'piAcp/session/clone': {
      const kind = method === 'piAcp/session/fork' ? 'fork' : 'clone';
      const previousSessionId = params.sessionId ?? lastSessionId;
      const entries = entriesOf(previousSessionId);
      let kept = entries;
      if (kind === 'fork') {
        const at = entries.findIndex((entry) => entry.id === params.entryId);
        if (at < 0) {
          send({
            jsonrpc: '2.0',
            id,
            error: { code: -32600, message: `Invalid entry ID for forking: ${params.entryId}` },
          });
          return;
        }
        kept = entries.slice(0, at);
      }
      const sessionId = newFakeSessionId();
      sessionEntries.set(sessionId, [...kept]);
      lastSessionId = sessionId;
      sendUpdate({
        sessionId: previousSessionId,
        update: {
          sessionUpdate: 'session_info_update',
          _meta: {
            piAcp: {
              rekey: { kind, sessionId, previousSessionId, sessionFile: `/tmp/fake/${sessionId}.jsonl` },
            },
          },
        },
      });
      sendUpdate({ sessionId, update: { sessionUpdate: 'plan', entries: [] } });
      send({
        jsonrpc: '2.0',
        id,
        result: {
          kind,
          cancelled: false,
          sessionId,
          previousSessionId,
          sessionFile: `/tmp/fake/${sessionId}.jsonl`,
        },
      });
      return;
    }

    default:
      send({ jsonrpc: '2.0', id, error: { code: -32601, message: `Method not found: ${method}` } });
  }
});

rl.on('close', () => {
  if (active) finishTurn(active, 'cancelled');
  process.exit(0);
});
