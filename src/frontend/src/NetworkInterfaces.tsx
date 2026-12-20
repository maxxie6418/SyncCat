import { useEffect, useId, useRef, useState } from 'react';
import type { Snapshot } from './model';
import type { Workspace } from './useWorkspace';
import { Card } from './ui';

type Copy = Workspace['copyValue'];
type Group = { name: string; ipv6: string[] };

function placeAddresses(panel: HTMLElement, trigger: HTMLElement) {
  const rect = trigger.getBoundingClientRect();
  const width = Math.min(352, innerWidth - 24);
  const side = rect.right + 8 + width <= innerWidth - 12;
  const above = rect.top - 16;
  const below = innerHeight - rect.bottom - 16;
  const flip = !side && below < 180 && above > below;
  const left = side ? rect.right + 8 : Math.max(12, rect.right - width);
  const top = side ? Math.max(12, Math.min(rect.top - 8, innerHeight - 268)) : rect.bottom + 4;
  Object.assign(panel.style, {
    left: left + 'px', top: flip ? 'auto' : top + 'px',
    bottom: flip ? innerHeight - rect.top + 4 + 'px' : 'auto',
    maxHeight: Math.min(256, side ? innerHeight - 24 : flip ? above : below) + 'px',
  });
}

function Address({ ip, copy }: { ip: string; copy: Copy }) {
  return <button className="net-copy" type="button" title={'复制 ' + ip}
    onClick={() => void copy(ip, '本地 IP')}>{ip}</button>;
}

function AddressList({ groups, copy, all = false }: { groups: Group[]; copy: Copy; all?: boolean }) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const panel = useRef<HTMLDivElement>(null);
  const title = all ? '全部 IPv6 地址' : groups[0].name + ' · IPv6';
  const label = all ? '查看全部 IPv6' : groups[0].ipv6.length + ' 个地址';

  useEffect(() => {
    if (!open) return;
    const element = panel.current!;
    function dismiss(event: Event) {
      if (element.matches(':popover-open') && event.target !== element) element.hidePopover();
    }
    window.addEventListener('resize', dismiss);
    document.addEventListener('scroll', dismiss, true);
    return () => {
      window.removeEventListener('resize', dismiss);
      document.removeEventListener('scroll', dismiss, true);
    };
  }, [open]);

  return <>
    <button ref={trigger} className={all ? 'net-all' : 'net-toggle'} type="button" popoverTarget={id}
      aria-label={all ? label : title + '，' + label}>{label}</button>
    <div ref={panel} id={id} className="net-pop" popover="auto" role="group" aria-label={title}
      onToggle={event => setOpen(event.newState === 'open')}
      onBeforeToggle={event => {
        if (event.newState === 'open') placeAddresses(event.currentTarget, trigger.current!);
      }}>
      <div className="net-bar"><strong>{title}</strong>
        <button type="button" aria-label="关闭地址列表" popoverTarget={id} popoverTargetAction="hide">×</button>
      </div>
      {groups.map(group => <div key={group.name}>
        {all && <div className="net-label">{group.name}</div>}
        {group.ipv6.map(ip => <Address key={ip} ip={ip} copy={copy} />)}
      </div>)}
    </div>
  </>;
}

export function NetworkInterfaces({ interfaces, web, copy }: {
  interfaces: NonNullable<Snapshot['localInterfaces']>; web: boolean; copy: Copy;
}) {
  const rows = interfaces.map(({ name, addresses }) => ({
    name, ipv4: addresses.filter(ip => !ip.includes(':')), ipv6: addresses.filter(ip => ip.includes(':')),
  }));
  const groups = rows.filter(row => row.ipv6.length);
  return <Card title={'网络接口 · ' + rows.length}
    tip={web ? '显示容器网卡。点击单个 IP 地址可复制。' : '点击单个 IP 地址可复制。'}
    action={groups.length > 0 && <AddressList all groups={groups} copy={copy} />}>
    {rows.length ? <div className="net-table">
      <div className="net-row net-head"><span>接口名称</span><span>IPv4</span><span>IPv6</span></div>
      {rows.map(row => <div className="net-row" key={row.name}>
        <div className="net-name" title={row.name}>{row.name}</div>
        <div className="net-ip" data-label="IPv4">{row.ipv4.length
          ? row.ipv4.map(ip => <Address key={ip} ip={ip} copy={copy} />) : '—'}</div>
        <div className="net-ip" data-label="IPv6">{row.ipv6.length
          ? <AddressList groups={[row]} copy={copy} /> : '—'}</div>
      </div>)}
    </div> : <p className="muted">暂无网络接口信息</p>}
  </Card>;
}
