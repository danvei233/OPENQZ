// RDP can legitimately be silent indefinitely, including after audio stops.
// Measure forward progress, never infer a failure from FPS or idle time alone.
(function (root) {
  'use strict'
  function create() {
    let prev, stalledVideo, blockedCopy, blockedRead, blockedWrite, firstAction, repeated, noPaintSince, lastAction, attempts
    return {
      tick(s) {
        if (!prev || s.now - prev.now > 5000 || s.now < prev.now) {
          prev = s
          stalledVideo = blockedCopy = blockedRead = blockedWrite = firstAction = null
          repeated = false
          noPaintSince = lastAction = null
          attempts = 0
        }
        const last = prev
        prev = s
        // A WebCodecs request can time out before a frame ever reaches copyTo.
        stalledVideo = s.videoInput > last.videoInput && s.videoOutput === last.videoOutput
          ? stalledVideo ?? s.now : null
        if (stalledVideo != null && s.now - stalledVideo >= 12000) return { reason: 'decoder' }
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
        // Audio, keepalives and pointer messages may continue on a frozen desktop.
        // Count separate attempts, including clicks that never reached the socket.
        if (!s.paints || s.paints !== last.paints || (lastAction != null && s.now - lastAction > 8000)) {
          noPaintSince = lastAction = null
          attempts = 0
        } else if (s.actions > last.actions && (lastAction == null || s.now - lastAction >= 3000)) {
          noPaintSince ??= s.now
          lastAction = s.now
          attempts++
        }
        if (blockedCopy != null && s.now - blockedCopy >= 12000) return { reason: 'decoder' }
        if (blockedRead != null && s.now - blockedRead >= 12000) return { reason: 'reader' }
        if (blockedWrite != null && s.now - blockedWrite >= 15000) return { reason: 'writer' }
        if (attempts >= 3 && s.now - noPaintSince >= 12000) return { reason: 'graphics' }
        if (repeated && s.now - firstAction >= 18000) return { reason: 'silent' }
        return null
      },
    }
  }
  root.freerdpDeadWatch = { create }
})(typeof window !== 'undefined' ? window : globalThis)
