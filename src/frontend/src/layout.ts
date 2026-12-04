// Keep navigation, section order and column widths independent of the engine.
export const navigation = [
  { id: 'overview', title: '总概览', group: '核心场景' },
  { id: 'spaces', title: '同步空间', group: '核心场景' },
  { id: 'network', title: '网络状态', group: '核心场景' },
  { id: 'browser', title: '内容浏览', group: '核心场景' },
  { id: 'devices', title: '设备管理', group: '设备与排障' },
  { id: 'activity', title: '活动日志', group: '设备与排障', webOnly: true },
  { id: 'recovery', title: '恢复管理', group: '设备与排障', webOnly: true },
  { id: 'diagnostics', title: 'AI 诊断中心', group: '设备与排障', webOnly: true },
  { id: 'backup', title: '容灾与备份', group: '服务与系统', webOnly: true },
  { id: 'extensions', title: '功能拓展', group: '服务与系统', webOnly: true },
  { id: 'settings', title: '系统设置', group: '服务与系统' },
  { id: 'developer', title: '开发者工具', group: '服务与系统' },
] as const;
export type Page = typeof navigation[number]['id'];

export const overviewLayout = [
  { row: 'kpis', cards: [
    { id: 'engine', title: '服务状态' },
    { id: 'spaceCount', title: '同步空间' },
    { id: 'devices', title: '在线设备' },
  ] },
  { row: 'activity', cards: [
    { id: 'topology', title: '实时网络拓扑与数据流向' },
    { id: 'tasks', title: '任务队列' },
  ] },
  { row: 'details', cards: [
    { id: 'spaces', title: '同步空间速览' },
    { id: 'application', title: '当前应用状态' },
  ] },
] as const;
