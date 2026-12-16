import { describe, expect, it } from 'vitest'

import { acceptsEmbedMessage, instanceEmbedUrl } from './instanceEmbed.mjs'

describe('instance workspace embed', () => {
  const admin = new URL('http://127.0.0.1:15173/admin/')

  it('uses the separate local portal in dev and same origin in a production build', () => {
    expect(instanceEmbedUrl(admin, '', true).href).toBe('http://127.0.0.1:15174/admin-instance.html')
    expect(instanceEmbedUrl(new URL('http://localhost:5173/admin/'), '', true).href).toBe('http://localhost:5188/admin-instance.html')
    expect(instanceEmbedUrl(new URL('https://cloud.example/admin/'), '', false).href).toBe('https://cloud.example/admin-instance.html')
  })

  it('allows a deployment to specify a portal origin and rejects invalid schemes and URLs', () => {
    expect(instanceEmbedUrl(admin, 'https://portal.example', false).href).toBe('https://portal.example/admin-instance.html')
    expect(() => instanceEmbedUrl(admin, 'https://portal.example/?session=x', false)).toThrow()
    expect(() => instanceEmbedUrl(admin, 'javascript:alert(1)', false)).toThrow()
    expect(() => instanceEmbedUrl(admin, 'http://portal.example', false)).toThrow()
  })

  it('routes messages only from the matching workspace and portal origin', () => {
    const source = {}
    const event = { origin: 'https://portal.example', source, data: { type: 'openqz:instance-embed:ready' } }
    expect(acceptsEmbedMessage(event, source, event.origin)).toBe(true)
    expect(acceptsEmbedMessage(event, {}, event.origin)).toBe(false)
    expect(acceptsEmbedMessage(event, source, 'https://other.example')).toBe(false)
    expect(acceptsEmbedMessage({ ...event, data: null }, source, event.origin)).toBe(false)
  })
})
