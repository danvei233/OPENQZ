import { computed, watch } from 'vue';
import { useConsoleContext } from '@/composables/useConsoleContext';
import { useDashboardStore } from '@/stores/dashboard';

export function useNetworkRulePage(props) {
  const store = useDashboardStore();
  const { canWrite, active } = useConsoleContext();
  const busy = computed(() => store.hasNetworkRuleApi && props.page.meta?.busy === true);
  const creationRestriction = computed(() => store.hasNetworkRuleApi
    ? props.page.meta?.creationRestriction ?? '正在读取规则配置信息。'
    : '');
  const canCreate = computed(() => canWrite.value && !busy.value && !creationRestriction.value);
  const canEdit = (row) => !!row && canWrite.value && !busy.value && row.editable !== false;
  const canRemove = (row) => !!row && canWrite.value && !busy.value && row.removable !== false;
  const refreshWhenActive = (reload, editing) => {
    if (store.hasNetworkRuleApi) {
      watch(active, (isActive) => {
        if (isActive && !editing.value) reload();
      }, { immediate: true });
    }
  };
  return { canWrite, busy, canCreate, canEdit, canRemove, creationRestriction, refreshWhenActive };
}
