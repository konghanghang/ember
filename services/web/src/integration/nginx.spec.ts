/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'

it('页面和静态资源仅允许本站及 Telegram 网页版嵌入', () => {
  const config = readFileSync('nginx.conf', 'utf8')
  const policies = [...config.matchAll(/add_header\s+Content-Security-Policy\s+"([^"]+)"\s+always;/gi)]
  expect(policies).toHaveLength(2)
  for (const [, policy] of policies) {
    const directives = policy.split(';').map(value => value.trim())
    expect(directives.filter(value => value.startsWith('frame-ancestors'))).toEqual([
      "frame-ancestors 'self' https://web.telegram.org",
    ])
  }
  expect(config).not.toMatch(/add_header\s+X-Frame-Options/i)
})
