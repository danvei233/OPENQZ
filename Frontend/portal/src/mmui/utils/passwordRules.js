const credentials = {
  panel: { label: '面板密码', min: 6, max: 72 },
  system: { label: '系统密码', min: 8, max: 128 },
};

export function passwordBounds(mode) {
  return mode === 'panel' ? credentials.panel : credentials.system;
}

export function validateChangedPassword(mode, value) {
  const text = String(value ?? '');
  const { label, min, max } = passwordBounds(mode);
  const length = new TextEncoder().encode(text).length;
  if (length < min || length > max) return `${label}需为 ${min}–${max} 字节`;
  if (/[\0\r\n]/.test(text)) return `${label}请使用单行文本`;
  return '';
}
