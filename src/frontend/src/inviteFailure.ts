import type { InspectionProgress, InviteChannel, InviteEvent } from './linkInvite';

const stages = {
  link: '检查链接与有效期', connect: '联系发送方', verify: '核验邀请', destination: '检查存储目录',
  claim: '向发送方申请加入', local_join: '在本机登记空间', bind: '绑定 Tailscale 设备',
  list: '读取 NAS 目录', create: '新建 NAS 文件夹', service: '联系 SyncCat 管理服务', join: '确认加入', inspect: '核验邀请',
};
type Stage = keyof typeof stages;
type Channel = InviteChannel | 'legacy';

const newLink = '请向发送方索取新链接和对应的识别码。';
const checkSpaces = '请先检查空间列表，确认尚未加入后再决定是否重试。';
const checkService = '请检查接收端的 SyncCat 是否正常运行，再刷新状态。';
const checkDirectory = '请选择可读写的空文件夹，避免与已有同步空间或归档目录重叠。';
const networkAdvice = {
  lan: '请确认两台设备在同一局域网，发送方的 SyncCat 正在运行，防火墙允许连接。',
  tailscale: '请确认两端已登录同一 Tailscale 网络，并且允许设备间通信。',
  syncthing: '请确认发送方的 SyncCat 仍在运行，检查双方的全局发现和同步中继设置。',
  https: '请确认接收节点能访问发送方配置的 HTTPS 入口。',
  legacy: '请确认发送方仍在线，且接收端能访问发送方网络。',
};

// These are display strings, never the transport's exception text. A server
// or IPC error may include the whole URL, a directory, or a device identifier.
const reasons = {
  invalid_link: ['请输入有效的 SyncCat 空间邀请链接。', '请重新复制完整链接，检查是否缺失字符或带有多余内容。'],
  invalid_pin: ['请填写 4 位数字识别码。', '请单独向发送方确认识别码，保留开头的零。'],
  expired: ['邀请已失效。', newLink],
  wrong_pin: ['邀请识别码不正确。', '请向发送方核对 4 位识别码。累计输错 5 次，链接将失效。'],
  limited: ['识别码累计输错 5 次，邀请已失效。', newLink],
  used: ['此邀请已被使用。', '请先查看空间列表。如需在另一台设备加入，请发送方重新邀请。'],
  proof: ['无法核验邀请设备的身份或邀请内容。', '请与发送方核对来源设备和空间，重新获取完整链接。'],
  preview_required: ['本机没有可用的核验记录。', '请重新打开链接，核验邀请并确认来源设备。'],
  busy: ['接收端正在处理其他任务。', '请等待其他任务完成后重试。'],
  engine: ['接收端的临时 Syncthing 引擎不可用。', checkService],
  session: ['未能建立或维持 Syncthing 临时连接。', networkAdvice.syncthing],
  publish: ['未能通过临时引擎发出邀请请求。', checkService],
  timeout: ['等待响应超时。', ''],
  dns: ['无法解析发送方的域名。', '请检查接收端的域名解析设置和发送方配置的入口域名。'],
  refused: ['最后尝试的地址拒绝了连接。', ''],
  unreachable: ['接收端无法到达目标网络或主机。', ''],
  network: ['暂时无法连接发送方。', ''],
  tls: ['无法建立可信的加密连接。', '请核对发送方的证书、入口域名和两端的系统时间。'],
  tailnet: ['Tailscale 网络或设备身份不可用。', networkAdvice.tailscale],
  response: ['收到的邀请回复无效或不完整。', '请核对双方的 SyncCat 版本，并确认使用了正确的邀请入口。'],
  sender: ['发送方暂时无法处理邀请。', '请发送方检查 SyncCat 的运行状态和共享空间。'],
  directory: ['接收目录检查未通过。', checkDirectory],
  identity: ['无法读取或验证本机设备身份。', checkService],
  registration: ['未能确认本机已登记空间。', checkSpaces],
  binding: ['空间已登记，Tailscale 设备绑定未完成。', '请恢复 Tailscale 连接后，在原设备上重试绑定。'],
  ended: ['本次等待已结束。', '请重新打开链接并核验。'],
  service: ['无法取得 SyncCat 管理服务的响应。', checkService],
  unavailable: ['本机同步引擎尚未就绪。', '请刷新引擎状态，确认引擎已启动后再试。'],
  unknown: ['没有收到具体的失败原因。', '请核对双方的运行状态与 SyncCat 版本。'],
} as const;
type Reason = keyof typeof reasons;

const directoryMessages = new Set([
  '所选同步目录已失效，请重新选择。', '请选择已有文件夹，不能选择磁盘根目录。', '目录路径无法表示为 UTF-8。',
  '首次接收请选择空文件夹或新建文件夹。', '无法读取接收目录，请重新选择。', '接收目录的位置发生变化，请重新选择。',
  '目录与已配置的同步空间重叠。', '目录与现有或历史归档重叠。请选择独立的目录。', '该 Folder ID 已用于其他空间或共享关系。',
  '此空间已登记其他同步模式，请查看现有空间设置。', '无法创建空间目录，请检查存储位置的写入权限。',
  'NAS 存储位置不可用。', '所选存储位置不可用，请检查目录挂载。', '目录不可用，请检查挂载、目录权限或是否与已有空间重叠。',
  '所选目录不存在或不可访问。', '无法选择磁盘根目录、应用数据目录或其上级目录。', '空间卷不可用。',
  '请输入单个有效的文件夹名。', '该名称已存在。', '无法新建文件夹，请检查 NAS 写入权限。',
]);

export type InviteAttempt = {
  action: 'inspect' | 'join' | 'pick';
  started: number;
  ended?: number;
  operation?: 'list' | 'create';
  channel?: InviteChannel;
  progress?: InspectionProgress;
  events?: InviteEvent[];
};

const eventMessages = {
  submitted: '提交邀请核验请求',
  waiting: '等待 Syncthing 连接',
  connected: '已确认双向通信，等待核验回复',
  interrupted: '暂时无法确认连接状态，继续等待',
  joining: '接收端正在处理加入请求',
} satisfies Record<InviteEvent['kind'], string>;

function logEntry(at: number, level: '信息' | '警告' | '失败', message: string) {
  const date = new Date(at);
  const time = date.toTimeString().slice(0, 8) + '.' + String(date.getMilliseconds()).padStart(3, '0');
  return { time, level, message };
}

function failureLog(attempt: InviteAttempt, ended: number, stage: string, cause: string) {
  const start = attempt.action === 'inspect' ? '检查邀请链接格式'
    : attempt.action === 'join' ? '提交加入空间请求'
    : attempt.operation ? stages[attempt.operation] : '选择本地存储目录';
  const lines = [logEntry(attempt.started, '信息', start)];
  for (const { at, kind } of attempt.events ?? []) {
    lines.push(logEntry(at, kind === 'interrupted' ? '警告' : '信息', eventMessages[kind]));
  }
  lines.push(logEntry(ended, '失败', stage + ' · ' + cause));
  return lines;
}

function member<T extends object>(table: T, key: unknown): key is keyof T {
  return typeof key === 'string' && Object.hasOwn(table, key);
}

function readFailure(error: unknown) {
  let text = error instanceof Error ? error.message : typeof error === 'string' ? error : '';
  let detail = error && typeof error === 'object' && 'inviteFailure' in error ? error.inviteFailure : null;
  // Tauri commands reject with a string. HTTP errors carry the fields directly.
  if (!detail && text.startsWith('{')) {
    try {
      const data = JSON.parse(text);
      detail = data.inviteFailure;
      text = typeof data.error === 'string' ? data.error : '';
    } catch { /* Unrecognized errors use a safe fallback. */ }
  }
  const meta = detail && typeof detail === 'object' ? detail as Record<string, unknown> : {};
  return {
    text,
    stage: member(stages, meta.stage) ? meta.stage : undefined,
    reason: member(reasons, meta.reason) ? meta.reason : undefined,
    channel: member(networkAdvice, meta.channel) ? meta.channel : undefined,
  };
}

// Older agents and the native directory picker only return plain errors.
function fallback(text: string, attempt: InviteAttempt): [Stage, Reason] {
  if (text === '暂时无法连接 SyncCat。') return ['service', 'service'];
  if (text === '管理服务繁忙，请重试。') return ['service', 'busy'];
  if (attempt.action === 'pick' || directoryMessages.has(text)) return [attempt.operation ?? 'destination', 'directory'];
  if (text === '请输入有效的 SyncCat 空间邀请链接。') return ['link', 'invalid_link'];
  if (text === '邀请识别码不正确。') return ['verify', 'wrong_pin'];
  if (text === '邀请已失效，请让发送方重新生成链接。') return ['verify', 'expired'];
  if (text === '识别码累计输错 5 次，邀请已失效，请重新生成链接。') return ['verify', 'limited'];
  if (text === '此邀请已被另一台设备使用。') return ['verify', 'used'];
  if (text === '无法核验邀请设备的身份。') return ['verify', 'proof'];
  if (text === '空间已登记，请在 Tailnet 可用后重试绑定。') return ['bind', 'binding'];
  if (text === '请先查看邀请并确认来源设备。') return ['verify', 'preview_required'];
  if (text === '邀请响应不完整，请检查双方版本。') return [attempt.action === 'join' ? 'join' : 'verify', 'response'];
  if (text === '无法读取邀请进度。') return ['service', 'response'];
  if (/^(无法启动本机后台|后台通信中断|后台响应超时|链接邀请当前不可用)/.test(text)) return ['service', 'service'];
  if (text.startsWith('后台正在处理其他请求')) return ['service', 'busy'];
  if (text.startsWith('暂时无法确认加入结果')) return ['join', 'timeout'];
  const stage = attempt.progress?.phase === 'verifying' ? 'verify' : 'connect';
  if (text.startsWith('核验超时')) return [attempt.progress?.session ? stage : 'service', 'timeout'];
  if (text.startsWith('暂时无法连接发送方')) return [attempt.action === 'join' ? 'join' : stage, 'network'];
  return [attempt.action, 'unknown'];
}

export function describeInviteFailure(error: unknown, attempt: InviteAttempt) {
  const meta = readFailure(error);
  const [reportedStage, reportedReason] = meta.stage && meta.reason ? [meta.stage, meta.reason] : fallback(meta.text, attempt);
  // A missing poll handle carries no evidence of how far a submitted join got.
  const stage = reportedReason === 'ended' && attempt.action === 'join' ? 'join' : reportedStage;
  const reason = meta.text === '引擎尚未就绪，请刷新或重试启动。' ? 'unavailable' : reportedReason;
  const session = attempt.progress?.session;
  const channel: Channel | undefined = meta.channel ?? (session ? 'syncthing'
    : member(networkAdvice, attempt.channel) ? attempt.channel : undefined);
  const [description, suggestion] = reasons[reason];
  let cause: string = directoryMessages.has(meta.text) ? meta.text : description;
  let summary = cause;
  let advice: string = suggestion || networkAdvice[channel ?? 'legacy'];
  if (reason === 'directory' && stage === 'list') advice = '请检查 NAS 挂载和目录读取权限，然后刷新目录列表。';
  if (reason === 'directory' && stage === 'create') advice = '请检查文件夹名是否可用，以及当前目录是否允许写入。';
  if (reason === 'timeout' && attempt.action === 'inspect') {
    summary = '核验超时。';
    if (stage === 'service') {
      cause = '未及时取得接收端的核验进度，无法确认是否已联系到发送方。';
      advice = checkService;
    } else if (channel === 'syncthing') {
      if (stage === 'verify') {
        cause = attempt.events?.at(-1)?.kind === 'connected' ? '等待发送方回复超时。' : '已观察到双向通信，但未及时收到核验结果。';
        advice = '请发送方确认 SyncCat 仍在运行、邀请仍然有效，再手动重试。';
      } else {
        cause = session === 'interrupted' || session === 'connected' ? '曾观察到双向通信，随后未能再次确认连接状态。'
          : '等待期间未确认与发送方建立双向通信。';
      }
    } else {
      cause = stage === 'verify' ? '已收到响应，但未能及时读完核验结果。' : '未能在时限内取得发送方的响应。';
    }
  } else if (['refused', 'unreachable', 'dns', 'tls'].includes(reason)) {
    summary = '暂时无法连接发送方。';
  } else if (reason === 'unknown') {
    summary = attempt.action === 'join' ? '暂时无法确认加入结果。' : '邀请核验未完成。';
  }
  if (attempt.action === 'join' && ['join', 'service', 'claim'].includes(stage)) {
    if (reason === 'timeout' || reason === 'ended') summary = '暂时无法确认加入结果，请先检查空间列表。';
    if (['timeout', 'network', 'response', 'service', 'unknown', 'ended', 'session'].includes(reason)) advice = checkSpaces;
  }
  const phase: InspectionProgress['phase'] | undefined = stage === 'link' ? 'format'
    : stage === 'verify' ? 'verifying' : stage === 'connect' ? 'connecting' : attempt.progress?.phase;
  const failedAt = (attempt.action === 'join' && stage !== 'join' ? '确认加入 · ' : '') + stages[stage];
  const ended = attempt.ended ?? Date.now();
  return {
    summary, cause, advice, channel, phase, reason,
    stage: failedAt, elapsed: Math.max(0, ended - attempt.started),
    log: failureLog(attempt, ended, failedAt, cause),
  };
}
