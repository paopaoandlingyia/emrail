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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { RateLimitSection } from '../rate-limit-section'

function SettingsFixture() {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setActions} />
      <SettingsPageProvider actionsContainer={actions}>
        <RateLimitSection
          defaultValues={{
            ModelRequestRateLimitEnabled: true,
            ModelRequestRateLimitCount: 0,
            ModelRequestRateLimitSuccessCount: 1000,
            ModelRequestRateLimitDurationMinutes: 1,
            ModelRequestRateLimitGroup: '',
            GroupUserConcurrencyLimits: '{}',
            countTokensMaxRequests: 20,
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

function renderRateLimits() {
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SettingsFixture />
    </QueryClientProvider>
  )
  return screen.getByRole('spinbutton', {
    name: 'Token count requests per user per 10 minutes',
  })
}

afterEach(() => vi.restoreAllMocks())

test('saving a new count limit updates only the count tokens option', async () => {
  const save = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  const input = renderRateLimits()

  expect(input).toHaveValue(20)
  await user.clear(input)
  await user.type(input, '12')
  await user.click(screen.getByRole('button', { name: 'Save rate limits' }))

  await waitFor(() =>
    expect(save).toHaveBeenCalledExactlyOnceWith('/api/option/', {
      key: 'count_tokens_rate_limit_setting.max_requests',
      value: 12,
    })
  )
})

test('entering zero marks the field invalid and prevents saving', async () => {
  const save = vi.spyOn(api, 'put')
  const user = userEvent.setup()
  const input = renderRateLimits()

  await user.clear(input)
  await user.type(input, '0')
  await user.click(screen.getByRole('button', { name: 'Save rate limits' }))

  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(save).not.toHaveBeenCalled()
})

test('only saves valid per-user concurrency limits independently of RPM', async () => {
  const save = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  renderRateLimits()
  const input = screen.getByRole('textbox', {
    name: 'Per-user concurrency limits by group',
  })
  const submit = screen.getByRole('button', { name: 'Save rate limits' })
  expect(input).toHaveValue('{}')
  for (const value of [
    'null',
    '[]',
    '{"default":0}',
    '{" ":1}',
    '{"vip":1.5}',
  ]) {
    fireEvent.input(input, { target: { value } })
    await user.click(submit)
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(save).not.toHaveBeenCalled()
  }
  const value = '{"default":3,"vip":5}'
  fireEvent.input(input, { target: { value } })
  await user.click(submit)
  await waitFor(() =>
    expect(save).toHaveBeenCalledExactlyOnceWith('/api/option/', {
      key: 'GroupUserConcurrencyLimits',
      value,
    })
  )
})
