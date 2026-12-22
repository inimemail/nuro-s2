import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import axios from 'axios'
import type { AxiosInstance } from 'axios'

// 需要在导入 client 之前设置 mock
vi.mock('@/i18n', () => ({
  getLocale: () => 'zh-CN',
}))

describe('API Client', () => {
  let apiClient: AxiosInstance

  beforeEach(async () => {
    localStorage.clear()
    // 每次测试重新导入以获取干净的模块状态
    vi.resetModules()
    const mod = await import('@/api/client')
    apiClient = mod.apiClient
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('discards a late profile 401 before attempting to refresh a different account', async () => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    const refresh = vi.spyOn(axios, 'post')
    const adapter = vi.fn(async config => {
      localStorage.setItem('auth_user', JSON.stringify({ id: 2 }))
      localStorage.setItem('auth_token', 'second')
      localStorage.setItem('refresh_token', 'replacement')
      throw { config, response: { status: 401, data: {} } }
    })
    apiClient.defaults.adapter = adapter
    await expect(apiClient.get('/auth/me')).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
    expect(refresh).not.toHaveBeenCalled()
    expect(adapter).toHaveBeenCalledTimes(1)
    expect(localStorage.getItem('auth_token')).toBe('second')
  })

  it.each(['switch', 'switch without refresh', 'new login'])('discards a late business 401 after %s', async mode => {
    const { advanceAuthGeneration } = await import('@/api/tokenRefresh')
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    const refresh = vi.spyOn(axios, 'post').mockRejectedValue(new Error('unexpected refresh'))
    const adapter = vi.fn(async config => {
      if (mode === 'new login') advanceAuthGeneration()
      else localStorage.setItem('auth_user', JSON.stringify({ id: 2 }))
      localStorage.setItem('auth_token', 'second')
      localStorage.setItem('token_expires_at', String(Date.now() + 600000))
      if (mode !== 'switch without refresh') localStorage.setItem('refresh_token', 'replacement')
      throw { config, response: { status: 401, data: {} } }
    })
    apiClient.defaults.adapter = adapter
    await expect(apiClient.post('/keys', { name: 'example' })).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
    expect(refresh).not.toHaveBeenCalled()
    expect(adapter).toHaveBeenCalledTimes(1)
    expect(localStorage.getItem('auth_token')).toBe('second')
  })

  it.each([200, 404])('ignores late data and monitoring side effects after switching accounts (%i)', async status => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    localStorage.setItem('ops_monitoring_enabled_cached', 'true')
    const dispatch = vi.spyOn(window, 'dispatchEvent')
    apiClient.defaults.adapter = async config => {
      localStorage.setItem('auth_user', JSON.stringify({ id: 2 }))
      localStorage.setItem('auth_token', 'second')
      if (status === 404) throw { config, response: { status, data: { message: 'Ops monitoring is disabled' } } }
      return { config, status, statusText: 'OK', headers: {}, data: { code: 0, data: { items: [{ user_id: 1 }] } } }
    }
    const url = status === 404 ? '/admin/ops/concurrency' : '/admin/usage'
    await expect(apiClient.get(url)).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
    expect(localStorage.getItem('ops_monitoring_enabled_cached')).toBe('true')
    expect(dispatch).not.toHaveBeenCalledWith(expect.objectContaining({ type: 'ops-monitoring-disabled' }))
  })

  it.each([['get', '/settings/public'], ['post', '/keys']])('preserves %s %s results after switching accounts', async (method, url) => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    apiClient.defaults.adapter = async config => {
      localStorage.setItem('auth_user', JSON.stringify({ id: 2 }))
      localStorage.setItem('auth_token', 'second')
      return { config, status: 200, statusText: 'OK', headers: {}, data: { code: 0, data: true } }
    }
    await expect(apiClient.request({ url, method })).resolves.toMatchObject({ data: true })
  })

  it('accepts a successful profile when a newer read failed in the same session', async () => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    let finish!: () => void
    const pending = new Promise<void>(resolve => { finish = resolve })
    let count = 0
    apiClient.defaults.adapter = async config => {
      if (++count > 1) throw { config, response: { status: 503, data: {} } }
      await pending
      return { config, status: 200, statusText: 'OK', headers: {}, data: { id: 1, balance: 5 } }
    }
    const first = apiClient.get('/auth/me')
    await expect(apiClient.get('/auth/me')).rejects.toMatchObject({ status: 503 })
    finish()
    await expect(first).resolves.toMatchObject({ data: { id: 1, balance: 5 } })
  })

  it('rechecks the original session just before dispatching a retry', async () => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    apiClient.interceptors.request.use(config => {
      if (config.headers.Authorization === 'Bearer rotated') {
        localStorage.setItem('auth_user', JSON.stringify({ id: 2 }))
        localStorage.setItem('auth_token', 'second')
      }
      return config
    })
    const adapter = vi.fn(async config => {
      localStorage.setItem('auth_token', 'rotated')
      localStorage.setItem('refresh_token', 'replacement')
      localStorage.setItem('token_expires_at', String(Date.now() + 600000))
      throw { config, response: { status: 401, data: {} } }
    })
    apiClient.defaults.adapter = adapter
    await expect(apiClient.post('/keys', { name: 'example' })).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
    expect(adapter).toHaveBeenCalledTimes(1)
    expect(localStorage.getItem('auth_token')).toBe('second')
  })

  it('retries once after token rotation in the same session', async () => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 1 }))
    localStorage.setItem('auth_token', 'first')
    const adapter = vi.fn(async config => {
      if (config.headers.Authorization === 'Bearer first') {
        localStorage.setItem('auth_token', 'rotated')
        localStorage.setItem('refresh_token', 'replacement')
        localStorage.setItem('token_expires_at', String(Date.now() + 600000))
        throw { config, response: { status: 401, data: {} } }
      }
      return { config, status: 200, statusText: 'OK', headers: {}, data: config.headers.Authorization }
    })
    apiClient.defaults.adapter = adapter
    await expect(apiClient.get('/keys')).resolves.toMatchObject({ data: 'Bearer rotated' })
    expect(adapter).toHaveBeenCalledTimes(2)
  })

  it.each([200, 401])('ignores a superseded login response with status %i', async status => {
    const { login } = await import('@/api/auth')
    apiClient.defaults.adapter = async config => {
      localStorage.setItem('auth_user', JSON.stringify({ id: 2 }))
      localStorage.setItem('auth_token', 'replacement')
      if (status === 401) throw { config, response: { status, data: {} } }
      return { config, status, statusText: 'OK', headers: {}, data: { access_token: 'first', user: { id: 1 } } }
    }
    await expect(login({ email: 'user@example.com', password: 'test' })).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
    expect(localStorage.getItem('auth_token')).toBe('replacement')
  })

  // --- 请求拦截器 ---

  describe('请求拦截器', () => {
    it('自动附加 Authorization 头', async () => {
      localStorage.setItem('auth_token', 'my-jwt-token')

      // 拦截实际请求
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 0, data: {} },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      await apiClient.get('/test')

      const config = adapter.mock.calls[0][0]
      expect(config.headers.get('Authorization')).toBe('Bearer my-jwt-token')
    })

    it('无 token 时不附加 Authorization 头', async () => {
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 0, data: {} },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      await apiClient.get('/test')

      const config = adapter.mock.calls[0][0]
      expect(config.headers.get('Authorization')).toBeFalsy()
    })

    it('GET 请求自动附加 timezone 参数', async () => {
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 0, data: {} },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      await apiClient.get('/test')

      const config = adapter.mock.calls[0][0]
      expect(config.params).toHaveProperty('timezone')
    })

    it('POST 请求不附加 timezone 参数', async () => {
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 0, data: {} },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      await apiClient.post('/test', { foo: 'bar' })

      const config = adapter.mock.calls[0][0]
      expect(config.params?.timezone).toBeUndefined()
    })

    it('请求默认带 withCredentials 以支持跨域 cookie', async () => {
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 0, data: {} },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      await apiClient.post('/auth/oauth/bind-token')

      const config = adapter.mock.calls[0][0]
      expect(config.withCredentials).toBe(true)
    })
  })

  // --- 响应拦截器 ---

  describe('响应拦截器', () => {
    it('code=0 时解包 data 字段', async () => {
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 0, data: { name: 'test' }, message: 'ok' },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      const response = await apiClient.get('/test')
      expect(response.data).toEqual({ name: 'test' })
    })

    it('code!=0 时拒绝并返回结构化错误', async () => {
      const adapter = vi.fn().mockResolvedValue({
        status: 200,
        data: { code: 1001, message: '参数错误', data: null },
        headers: {},
        config: {},
        statusText: 'OK',
      })
      apiClient.defaults.adapter = adapter

      await expect(apiClient.get('/test')).rejects.toEqual(
        expect.objectContaining({
          code: 1001,
          message: '参数错误',
        })
      )
    })
  })

  // --- 401 Token 刷新 ---

  describe('401 Token 刷新', () => {
    it('无 refresh_token 时 401 清除 localStorage', async () => {
      localStorage.setItem('auth_token', 'expired-token')
      // 不设置 refresh_token

      // Mock window.location
      const originalLocation = window.location
      Object.defineProperty(window, 'location', {
        value: { ...originalLocation, pathname: '/dashboard', href: '/dashboard' },
        writable: true,
      })

      const adapter = vi.fn().mockRejectedValue({
        response: {
          status: 401,
          data: { code: 'TOKEN_EXPIRED', message: 'Token expired' },
        },
        config: {
          url: '/test',
          headers: { Authorization: 'Bearer expired-token' },
        },
        code: 'ERR_BAD_REQUEST',
      })
      apiClient.defaults.adapter = adapter

      await expect(apiClient.get('/test')).rejects.toBeDefined()

      expect(localStorage.getItem('auth_token')).toBeNull()

      // 恢复 location
      Object.defineProperty(window, 'location', {
        value: originalLocation,
        writable: true,
      })
    })
  })

  // --- 网络错误 ---

  describe('网络错误', () => {
    it('网络错误返回 status 0 的错误', async () => {
      const adapter = vi.fn().mockRejectedValue({
        code: 'ERR_NETWORK',
        message: 'Network Error',
        config: { url: '/test' },
        // 没有 response
      })
      apiClient.defaults.adapter = adapter

      await expect(apiClient.get('/test')).rejects.toEqual(
        expect.objectContaining({
          status: 0,
          message: 'Network error. Please check your connection.',
        })
      )
    })
  })

  // --- 请求取消 ---

  describe('请求取消', () => {
    it('取消的请求保持原始取消错误', async () => {
      const source = axios.CancelToken.source()

      const adapter = vi.fn().mockRejectedValue(
        new axios.Cancel('Operation canceled')
      )
      apiClient.defaults.adapter = adapter

      await expect(
        apiClient.get('/test', { cancelToken: source.token })
      ).rejects.toBeDefined()
    })
  })
})
