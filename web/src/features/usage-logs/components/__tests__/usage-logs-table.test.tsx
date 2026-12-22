/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, onTestFinished, test, vi } from 'vitest'

import { PageFooterProvider } from '@/components/layout/components/page-footer'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { usageLogSchema } from '../../data/schema'
import { UsageLogsProvider, useUsageLogsContext } from '../usage-logs-provider'
import { UsageLogsTable } from '../usage-logs-table'

function LogsFixture() {
  const { viewScope, setViewScope } = useUsageLogsContext()
  return (
    <>
      <button
        type='button'
        onClick={() => setViewScope(viewScope === 'all' ? 'self' : 'all')}
      >
        Switch scope
      </button>
      <UsageLogsTable logCategory='common' />
    </>
  )
}

async function renderLogs(props: {
  role: number
  enabledPlans: boolean[]
  activeSubscription: boolean
  empty?: boolean
  failSearch?: boolean
  deferredCount?: Promise<number>
}) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'tester', role: props.role })
  const records = ['wallet', 'subscription'].map((source, index) =>
    usageLogSchema.parse({
      id: index + 1,
      user_id: 1,
      created_at: 1788840000,
      type: 2,
      content: '',
      quota: 5000,
      other: JSON.stringify({ billing_source: source }),
    })
  )
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (props.failSearch && url.startsWith('/api/log')) {
      throw new Error('timeout')
    }
    if (props.empty && url.startsWith('/api/log?')) {
      return { data: { success: true, data: { items: [], total: 0 } } }
    }
    let data: unknown = { quota: 0, rpm: 0, tpm: 0 }
    if (url === '/api/subscription/admin/plans') {
      data = props.enabledPlans.map((enabled) => ({ plan: { enabled } }))
    } else if (url === '/api/subscription/self') {
      data = {
        subscriptions: props.activeSubscription
          ? [{ subscription: { status: 'active' } }]
          : [],
        all_subscriptions: [{ subscription: { status: 'expired' } }],
      }
    } else if (
      url.startsWith('/api/log?') ||
      url.startsWith('/api/log/self?')
    ) {
      if (url.includes('mode=count')) {
        data = { total: await props.deferredCount }
      } else {
        data = {
          items: records,
          total: props.deferredCount ? 101 : records.length,
          total_pending: !!props.deferredCount && url.includes('mode=page'),
        }
      }
    } else if (url === '/api/group/') {
      data = []
    } else if (url === '/api/user/self/groups') {
      data = {}
    }
    return { data: { success: true, data } }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const logs = createRoute({
    getParentRoute: () => auth,
    path: '/usage-logs/$section',
    component: LogsFixture,
    validateSearch: (search: Record<string, unknown>) => search,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([logs])]),
    history: createMemoryHistory({ initialEntries: ['/usage-logs/common'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: 1, retryDelay: 0 } },
  })
  const footer = document.createElement('div')
  document.body.appendChild(footer)
  onTestFinished(() => footer.remove())
  render(
    <PageFooterProvider container={footer}>
      <QueryClientProvider client={client}>
        <UsageLogsProvider>
          <RouterProvider router={router} />
        </UsageLogsProvider>
      </QueryClientProvider>
    </PageFooterProvider>
  )
  if (props.empty || props.failSearch || props.deferredCount) return client
  await screen.findAllByText('$0.01')
  await waitFor(() => expect(client.isFetching()).toBe(0))
  return client
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  localStorage.clear()
})

test.each([{ enabledPlans: [] }, { enabledPlans: [false] }])(
  'hides the wallet icon in admin view when no plan is enabled but keeps the subscription marker ($enabledPlans)',
  async ({ enabledPlans }) => {
    await renderLogs({
      role: ROLE.ADMIN,
      enabledPlans,
      activeSubscription: true,
    })

    expect(
      screen.queryByRole('img', { name: 'Wallet' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Subscription' })).toBeVisible()
  }
)

test('shows both source icons in admin view when any system plan is enabled', async () => {
  await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [false, true],
    activeSubscription: false,
  })

  expect(screen.getByRole('img', { name: 'Wallet' })).toBeVisible()
  expect(screen.getByRole('img', { name: 'Subscription' })).toBeVisible()
})

test('keeps the subscription marker on a subscription-billed log for a user with only expired subscriptions', async () => {
  await renderLogs({
    role: ROLE.USER,
    enabledPlans: [true],
    activeSubscription: false,
  })

  expect(screen.queryByRole('img', { name: 'Wallet' })).not.toBeInTheDocument()
  expect(screen.getByRole('img', { name: 'Subscription' })).toBeVisible()
})

test('shows both source icons for a user with an active subscription', async () => {
  await renderLogs({
    role: ROLE.USER,
    enabledPlans: [],
    activeSubscription: true,
  })

  expect(screen.getByRole('img', { name: 'Wallet' })).toBeVisible()
  expect(screen.getByRole('img', { name: 'Subscription' })).toBeVisible()
})

test('uses personal subscriptions when an admin switches to only-self view', async () => {
  const user = userEvent.setup()
  const client = await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [true],
    activeSubscription: false,
  })
  expect(screen.getByRole('img', { name: 'Wallet' })).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Switch scope' }))
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(screen.queryByRole('img', { name: 'Wallet' })).not.toBeInTheDocument()
  expect(screen.getByRole('img', { name: 'Subscription' })).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Switch scope' }))
  expect(await screen.findByRole('img', { name: 'Wallet' })).toBeVisible()
})

test('failed log requests show errors instead of empty results or zero usage without retrying', async () => {
  await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [],
    activeSubscription: false,
    failSearch: true,
  })
  expect((await screen.findAllByText('Failed to load logs'))[0]).toBeVisible()
  expect(screen.getByText('Failed to query statistics')).toBeVisible()
  expect(screen.queryByText('No Logs Found')).not.toBeInTheDocument()
  expect(
    vi.mocked(api.get).mock.calls.filter(([url]) => url.startsWith('/api/log'))
  ).toHaveLength(2)
})

test('log rows are visible while the matching total is still pending', async () => {
  let resolveCount!: (value: number) => void
  const count = new Promise<number>((resolve) => {
    resolveCount = resolve
  })
  await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [],
    activeSubscription: false,
    deferredCount: count,
  })
  await screen.findAllByText('$0.01')
  await waitFor(() =>
    expect(
      vi.mocked(api.get).mock.calls.some(([url]) => url.includes('mode=count'))
    ).toBe(true)
  )
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeEnabled()
  expect(screen.queryByText('101')).not.toBeInTheDocument()
  resolveCount(321)
  expect(await screen.findByText('321')).toBeVisible()
})

test('a successful empty log search shows the empty state and skips counting', async () => {
  await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [],
    activeSubscription: false,
    empty: true,
  })
  expect((await screen.findAllByText('No Logs Found'))[0]).toBeVisible()
  expect(screen.queryByText('Failed to load logs')).not.toBeInTheDocument()
  expect(
    vi.mocked(api.get).mock.calls.filter(([url]) => url.startsWith('/api/log?'))
  ).toHaveLength(1)
})

test('switching to personal logs cancels the outstanding admin count', async () => {
  await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [],
    activeSubscription: false,
    deferredCount: new Promise<number>(() => {}),
  })
  await screen.findAllByText('$0.01')
  const pending = vi
    .mocked(api.get)
    .mock.calls.find(([url]) => url.includes('mode=count'))
  expect(pending?.[1]?.signal?.aborted).toBe(false)
  await userEvent.click(screen.getByRole('button', { name: 'Switch scope' }))
  await waitFor(() => expect(pending?.[1]?.signal?.aborted).toBe(true))
  expect(await screen.findByRole('img', { name: 'Subscription' })).toBeVisible()
})

test('a failed total keeps the page usable without retrying the count', async () => {
  let rejectCount!: (reason: Error) => void
  const count = new Promise<number>((_, reject) => {
    rejectCount = reject
  })
  const client = await renderLogs({
    role: ROLE.ADMIN,
    enabledPlans: [],
    activeSubscription: false,
    deferredCount: count,
  })
  await screen.findAllByText('$0.01')
  rejectCount(new Error('timeout'))
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(screen.getAllByText('$0.01')[0]).toBeVisible()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeEnabled()
  expect(
    vi.mocked(api.get).mock.calls.filter(([url]) => url.includes('mode=count'))
  ).toHaveLength(1)
})
