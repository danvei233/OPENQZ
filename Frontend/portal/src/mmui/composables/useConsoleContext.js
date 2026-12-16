import { inject, ref } from 'vue';

export const consoleContext = Symbol('mmui console context');
const defaults = { embedded: ref(false), canWrite: ref(true), active: ref(true) };

export function useConsoleContext() {
  return inject(consoleContext, defaults);
}
