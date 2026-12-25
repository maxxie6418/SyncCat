import source from './assets/synccat-logo.svg?raw';
import type { NodeStatus } from './model';
import './status-logo.css';

// Only the bundled SVG is inlined. Keep both strokes on the original paths.
const artwork = { __html: source.replace('#1E293B', 'currentColor').replace('#2563EB', 'var(--logo-accent)') };

export function StatusLogo({ health, ...props }: { health: NodeStatus }) {
  return <span className="app-logo" data-accent={health.accent} title={health.label}
    aria-hidden="true" {...props} dangerouslySetInnerHTML={artwork} />;
}
