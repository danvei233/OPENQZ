import { message } from 'ant-design-vue';
import { useDashboardStore } from '@/stores/dashboard';
import { useConsoleContext } from '@/composables/useConsoleContext';
import { useActionLocks } from '@/composables/useActionLocks';
import { openVncWindow } from '@/utils/vncWindow';
import { triggerHostRemoteAccess } from '@/utils/remoteAccess';

export function useRemoteConnection() {
  const store = useDashboardStore();
  const { canWrite } = useConsoleContext();
  const { isActionLoading, runWithActionLoading } = useActionLocks();

  function openVncConsole(kind = 'console') {
    if (!canWrite.value) return;
    return runWithActionLoading(kind, async () => {
      const popup = window.open('', '_blank');
      try {
        const target = await store.openVnc(kind);
        if (!target) throw new Error('暂未获取到远程连接地址');
        await openVncWindow(popup, target);
      } catch (error) {
        popup?.close();
        message.error(error?.message || '远程连接打开失败');
      }
    });
  }

  function downloadRdpLoginScript() {
    if (!canWrite.value || !store.host.remoteAddress) return;
    return runWithActionLoading('local', async () => {
      try {
        const { systemPassword } = await store.getCredentials();
        if (canWrite.value) await triggerHostRemoteAccess({ ...store.host, systemPassword });
      } catch (error) {
        message.error(error?.message || '读取远程登录凭据失败');
      }
    });
  }

  return { isActionLoading, openVncConsole, downloadRdpLoginScript };
}
