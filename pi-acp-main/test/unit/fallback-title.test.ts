import test from 'node:test'
import assert from 'node:assert/strict'
import {
  IMAGE_TITLE,
  fallbackTitleFromContent,
  fallbackTitleFromText,
  stripLeadingAttachmentPaths
} from '../../src/acp/fallback-title.js'

test('fallback title keeps text after a leading clipboard image path', () => {
  const raw = '/var/folders/8v/xyz/T/pi-clipboard-a6dca4df-d173-490d-923e.png 右上角这几个按钮是做什么的'
  assert.equal(fallbackTitleFromText(raw), '右上角这几个按钮是做什么的')
})

test('fallback title strips multiple leading attachment paths', () => {
  const raw = '/var/folders/a/one.png /private/var/folders/b/two.jpg 把背景改成蓝色天空'
  assert.equal(fallbackTitleFromText(raw), '把背景改成蓝色天空')
})

test('fallback title uses [Image] when only paths remain', () => {
  assert.equal(fallbackTitleFromText('/var/folders/a/one.png'), IMAGE_TITLE)
  assert.equal(fallbackTitleFromText('', true), IMAGE_TITLE)
})

test('fallback title leaves normal text and URLs alone', () => {
  assert.equal(fallbackTitleFromText('  修复会话名称  '), '修复会话名称')
  assert.equal(fallbackTitleFromText('https://github.com/ELY-Open-Source/CrychicUI 看看'), 'https://github.com/ELY-Open-Source/CrychicUI 看看')
  assert.equal(fallbackTitleFromText('/name My Session'), '/name My Session')
})

test('fallback title truncates on code points', () => {
  const title = '左'.repeat(100)
  const got = fallbackTitleFromText(title)
  assert.equal(Array.from(got ?? '').length, 80)
})

test('stripLeadingAttachmentPaths reports whether it removed anything', () => {
  assert.deepEqual(stripLeadingAttachmentPaths('hello world'), { text: 'hello world', hadPaths: false })
  assert.deepEqual(stripLeadingAttachmentPaths('/var/folders/a.png hello'), { text: 'hello', hadPaths: true })
})

test('fallback title reads pi message content arrays', () => {
  assert.equal(
    fallbackTitleFromContent([
      { type: 'text', text: '/var/folders/a.png 看看这个项目' },
      { type: 'image' }
    ]),
    '看看这个项目'
  )
  assert.equal(fallbackTitleFromContent([{ type: 'image' }]), IMAGE_TITLE)
  assert.equal(fallbackTitleFromContent('hello'), 'hello')
})
