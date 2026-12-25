type Preference = 'remoteProgress' | 'watchNotices' | 'watchSystem';

export function preference(key: Preference) {
  try {
    const saved = localStorage.getItem('synccat.' + key);
    if (saved !== null) return saved === '1';
  } catch { /* Fall back to local defaults when storage is disabled. */ }
  return key === 'remoteProgress';
}

export function setPreference(key: Preference, enabled: boolean) {
  localStorage.setItem('synccat.' + key, enabled ? '1' : '0');
}
