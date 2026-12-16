// RDP can legitimately be silent indefinitely, including after audio stops.
// Measure forward progress, never infer a failure from FPS or idle time alone.
(function (root) {
  'use strict'
  function create() {
    let prev, blockedCopy, blockedRead, blockedWrite, firstAction, repeated
    return {
      tick(s) {
        if (!prev || s.now - prev.now > 5000 || s.now < prev.now) {
          prev = s
          blockedCopy = blockedRead = blockedWrite = firstAction = null
          repeated = false
        }
        const last = prev
        prev = s
        blockedCopy = s.copy && s.copy === last.copy ? blockedCopy ?? s.now : null
        blockedRead = s.pending > 0 && s.read === last.read ? blockedRead ?? s.now : null
        // sent - buffered advances even when a producer fills the buffer faster than it drains.
        blockedWrite = s.buffered > 0 && s.sent - s.buffered === last.sent - last.buffered
          ? blockedWrite ?? s.now : null
        if (s.messages !== last.messages) {
          firstAction = null
          repeated = false
        } else if (s.actions > last.actions && s.sent > last.sent) {
          firstAction ??= s.now
          if (s.now - firstAction >= 3000) repeated = true
        }
        if (blockedCopy != null && s.now - blockedCopy >= 12000) return { reason: 'decoder' }
        if (blockedRead != null && s.now - blockedRead >= 12000) return { reason: 'reader' }
        if (blockedWrite != null && s.now - blockedWrite >= 15000) return { reason: 'writer' }
        if (repeated && s.now - firstAction >= 18000) return { reason: 'silent' }
        return null
      },
    }
  }
  root.freerdpDeadWatch = { create }
})(typeof window !== 'undefined' ? window : globalThis)
