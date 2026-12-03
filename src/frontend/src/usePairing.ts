import { useEffect, useState } from 'react';
import type { Snapshot } from './model';

export function usePairing(snapshot: Snapshot | null) {
  const closesAt = snapshot?.pairingClosesAt;
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!closesAt) return;
    const deadline = closesAt;
    let timer: number | undefined;
    function tick() {
      const current = Date.now();
      setNow(current);
      const remaining = deadline - current;
      if (remaining > 0) timer = window.setTimeout(tick, remaining % 1000 || 1000);
    }
    tick();
    return () => window.clearTimeout(timer);
  }, [closesAt]);
  const seconds = closesAt ? Math.max(0, Math.ceil((closesAt - now) / 1000)) : 0;
  const configured = new Set(snapshot?.devices?.map(device => device.id));
  const requests = seconds > 0 ? snapshot?.pendingDevices?.filter(device => !configured.has(device.id)) : undefined;
  return { seconds, requests };
}
