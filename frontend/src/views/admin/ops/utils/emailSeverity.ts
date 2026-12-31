import type { AlertSeverity } from '../types'

type Translate = (key: string) => string
const levels = { P0: 'critical', P1: 'warning', P2: 'info', P3: 'info' } as const

export function alertPriorityLabel(priority: string, t: Translate) {
  const level = Object.prototype.hasOwnProperty.call(levels, priority) ? levels[priority as keyof typeof levels] : undefined
  return level ? `${priority} · ${t('common.' + level)}` : priority
}

export function emailSeverityOptions(t: Translate): Array<{ value: AlertSeverity | ''; label: string }> {
  return [
    { value: '', label: t('admin.ops.email.minSeverityAll') },
    { value: 'critical', label: t('common.critical') + ' · P0' },
    { value: 'warning', label: t('common.warning') + ' · P1' },
    { value: 'info', label: t('common.info') + ' · P2 / P3' }
  ]
}
