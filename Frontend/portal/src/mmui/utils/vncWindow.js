const readyMessage = 'openqz:vnc:ready';
const connectionMessage = 'openqz:vnc:connection';

export function openVncWindow(popup, connection) {
  if (typeof connection === 'string') {
    const target = new URL(connection, window.location.origin);
    if (!['http:', 'https:'].includes(target.protocol)) throw new Error('VNC 地址无效。');
    if (popup) {
      popup.opener = null;
      popup.location.href = target.href;
    } else {
      window.open(target.href, '_blank', 'noopener,noreferrer');
    }
    return;
  }

  if (!popup) throw new Error('请允许浏览器打开 VNC 窗口。');
  return new Promise((resolve, reject) => {
    const origin = window.location.origin;
    const finish = () => {
      window.removeEventListener('message', receive);
      window.clearTimeout(timeout);
    };
    const receive = (event) => {
      if (event.source !== popup || event.origin !== origin || event.data?.type !== readyMessage) return;
      finish();
      popup.postMessage({ type: connectionMessage, connection }, origin);
      resolve();
    };
    const timeout = window.setTimeout(() => {
      finish();
      reject(new Error('VNC 窗口未响应。'));
    }, 8000);
    window.addEventListener('message', receive);
    try {
      popup.location.href = '/openqz-vnc.html?embed';
    } catch (error) {
      finish();
      reject(error);
    }
  });
}
