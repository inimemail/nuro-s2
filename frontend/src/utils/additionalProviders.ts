const providers = {
  command_code: { label: 'Command Code', host: 'api.commandcode.ai', baseURL: 'https://api.commandcode.ai/provider/v1' },
  cline: { label: 'Cline', host: 'api.cline.bot', baseURL: 'https://api.cline.bot/api/v1' }
} as const

export const additionalProviderOptions = [
  { value: 'command_code', label: providers.command_code.label },
  { value: 'cline', label: providers.cline.label }
] as const

export function getAdditionalProvider(platform?: string) {
  if (platform === 'command_code' || platform === 'cline') return providers[platform]
}

export function supportsAdditionalProviderUsage(platform: string, baseURL: string): boolean {
  const provider = getAdditionalProvider(platform)
  if (!provider) return false
  try {
    const endpoint = new URL(baseURL || provider.baseURL)
    return endpoint.protocol === 'https:' && endpoint.hostname === provider.host &&
      !endpoint.username && !endpoint.password && !endpoint.port
  } catch {
    return false
  }
}
