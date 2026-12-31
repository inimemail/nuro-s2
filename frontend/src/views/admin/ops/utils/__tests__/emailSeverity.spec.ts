import { expect, it } from 'vitest'
import { alertPriorityLabel, emailSeverityOptions } from '../emailSeverity'

it('translates all priorities without changing persisted email thresholds', () => {
  for (const locale of ['en', 'zh']) {
    const t = (key: string) => locale + '.' + key
    expect(emailSeverityOptions(t).map(o => o.value)).toEqual(['', 'critical', 'warning', 'info'])
    expect(alertPriorityLabel('P3', t)).toBe('P3 · ' + locale + '.common.info')
    expect(alertPriorityLabel('custom', t)).toBe('custom')
  }
})
