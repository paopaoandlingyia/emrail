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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { JsonCodeEditor } from '@/components/json-code-editor'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

export function ConcurrencyLimitField() {
  const { t } = useTranslation()
  const { control } = useFormContext<{ GroupUserConcurrencyLimits: string }>()
  return (
    <FormField
      control={control}
      name='GroupUserConcurrencyLimits'
      render={({ field, fieldState }) => (
        <FormItem>
          <FormLabel>{t('Per-user concurrency limits by group')}</FormLabel>
          <FormControl>
            <JsonCodeEditor
              value={field.value}
              onChange={field.onChange}
              name={field.name}
              onBlur={field.onBlur}
              textareaRef={field.ref}
              heightClassName='h-32'
              aria-invalid={fieldState.invalid}
            />
          </FormControl>
          <FormDescription>
            {t(
              'Applies even when rate limiting is off. Unlisted groups have no concurrency limit.'
            )}{' '}
            {t('Example:')} <code>{'{"default": 3, "vip": 5}'}</code>
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
