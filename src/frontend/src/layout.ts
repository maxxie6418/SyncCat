// Keep the prototype's navigation, section order and column widths independent of the engine.
export const navigation = [
  { id: 'overview', title: '总概览', group: '核心场景' },
  { id: 'spaces', title: '同步空间', group: '核心场景' },
  { id: 'devices', title: '设备管理', group: '设备与排障' },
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
