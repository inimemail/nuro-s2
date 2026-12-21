import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import VideoRelayControl from '../VideoRelayControl.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('VideoRelayControl', () => {
  it('requires explicit opt-in and has no inherited state', async () => {
    const wrapper = mount(VideoRelayControl, { props: { modelValue: false, disabled: false } })
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    await wrapper.get('input').setValue(true)
    expect(wrapper.emitted('update:modelValue')).toEqual([[true]])
  })

  it('explains a blocked relay and still allows an old grant to be removed', async () => {
    const wrapper = mount(VideoRelayControl, { props: { modelValue: false, disabled: true } })
    expect(wrapper.get('input').element.disabled).toBe(true)
    expect(wrapper.text()).toContain('videoRelayDisabled')
    await wrapper.setProps({ modelValue: true })
    expect(wrapper.get('input').element.disabled).toBe(false)
    await wrapper.get('input').setValue(false)
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })
})
