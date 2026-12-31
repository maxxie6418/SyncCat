import { desktop } from '../runtime';
import { api } from '../web/requests';
import { consoleURL } from '../web/consoleState';
import type { Job, View } from './model';

export function send(web: boolean, space: string, device: string, revision: number, job: Job, signal?: AbortSignal) {
  const body = { ...job, space, revision, device };
  return web ? api<View>(consoleURL('sharing'), body, signal) : desktop.sharing<View>(body);
}
