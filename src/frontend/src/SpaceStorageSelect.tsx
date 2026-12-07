import type { SpaceStorage } from './model';

export function SpaceStorageSelect({ value, onChange, available, disabled }: {
  value: SpaceStorage; onChange: (value: SpaceStorage) => void; available?: boolean; disabled?: boolean;
}) {
  if (!available && value === 'default') return null;
  return <label className="app-modal-field">存储位置
    <select value={value} onChange={event => onChange(event.currentTarget.value === 'nas' ? 'nas' : 'default')} disabled={disabled}>
      <option value="default">默认存储</option>
      <option value="nas" disabled={!available}>{available ? 'NAS 目录' : 'NAS 目录（不可用）'}</option>
    </select>
  </label>;
}
