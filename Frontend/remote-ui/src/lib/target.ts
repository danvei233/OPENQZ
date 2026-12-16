// Added only by the loopback companion. A public build has no SSH destination.
export const localTarget =
  document.querySelector<HTMLMetaElement>('meta[name="ssh-target"]')?.content ||
  ''
