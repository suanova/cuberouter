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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'

const smsSchema = z.object({
  SmsVerificationEnabled: z.boolean(),
  SmsDebugMode: z.boolean(),
  UsmsEndpoint: z.string(),
  UsmsPublicKey: z.string(),
  UsmsPrivateKey: z.string(),
  UsmsProjectId: z.string(),
  UsmsTemplateId: z.string(),
  UsmsSigContent: z.string(),
  UsmsTemplateParams: z.string(),
  UsmsTimeoutSeconds: z.number().int().min(1).max(60),
})

type SmsFormValues = z.infer<typeof smsSchema>

type SmsVerificationSectionProps = {
  defaultValues: SmsFormValues
}

// The gateway credentials do not go through a config file: they are stored as
// options in the database, so they can be corrected here without a redeploy.
export function SmsVerificationSection({
  defaultValues,
}: SmsVerificationSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const formDefaults = useMemo<SmsFormValues>(() => ({ ...defaultValues }), [
    defaultValues,
  ])

  const form = useForm<SmsFormValues>({
    resolver: zodResolver(smsSchema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)

  const onSubmit = async (data: SmsFormValues) => {
    const updates: Array<{ key: string; value: string | boolean | number }> = []

    Object.entries(data).forEach(([key, value]) => {
      if (value !== defaultValues[key as keyof SmsFormValues]) {
        updates.push({ key, value })
      }
    })

    // The switch is saved last: the server refuses to enable the channel
    // while the credentials are still empty, and this form can change both in
    // one save.
    updates.sort((a, b) => {
      const aSwitch = a.key === 'SmsVerificationEnabled'
      const bSwitch = b.key === 'SmsVerificationEnabled'
      if (aSwitch === bSwitch) return 0
      return aSwitch ? 1 : -1
    })

    for (const update of updates) {
      await updateOption.mutateAsync(update)
    }
  }

  return (
    <SettingsSection title={t('SMS Verification')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />

          <FormField
            control={form.control}
            name='SmsVerificationEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('SMS Verification')}</FormLabel>
                  <FormDescription>
                    {t('Send verification codes by mobile phone')}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <FormField
            control={form.control}
            name='SmsDebugMode'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('SMS Debug Mode')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Log verification codes instead of sending them. Never leave this on in production'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsEndpoint'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Endpoint')}</FormLabel>
                <FormControl>
                  <Input placeholder='https://api.ucloud.cn' {...field} />
                </FormControl>
                <FormDescription>
                  {t(
                    'Leave empty to use the default gateway. Do not point it at the brand domain unless support asks for it'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='UsmsPublicKey'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Public Key')}</FormLabel>
                <FormControl>
                  <Input placeholder='ucloudsomeone@example.com1234567890' {...field} />
                </FormControl>
                <FormDescription>
                  {t('API key from the USMS console, paired with the private key')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsPrivateKey'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Private Key')}</FormLabel>
                <FormControl>
                  <Input type='password' autoComplete='off' {...field} />
                </FormControl>
                <FormDescription>
                  {t('Shown only once when the key pair is created')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsProjectId'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Project ID')}</FormLabel>
                <FormControl>
                  <Input placeholder='org-xxxxxx' {...field} />
                </FormControl>
                <FormDescription>
                  {t('Required for sub-accounts; leave empty for a primary account')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsTemplateId'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Template ID')}</FormLabel>
                <FormControl>
                  <Input placeholder='UTAxxxxxxxx' {...field} />
                </FormControl>
                <FormDescription>
                  {t('Template approved in the USMS console')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsSigContent'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Signature')}</FormLabel>
                <FormControl>
                  <Input placeholder={t('YourApp')} {...field} />
                </FormControl>
                <FormDescription>
                  {t('Approved signature text; required for mainland numbers')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsTemplateParams'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Template Variables')}</FormLabel>
                <FormControl>
                  <Input placeholder='{code},{minutes}' {...field} />
                </FormControl>
                <FormDescription>
                  {t(
                    'Comma-separated in template order: {code} is the code, {minutes} the validity window'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UsmsTimeoutSeconds'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('USMS Timeout (seconds)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={60}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value) || 0)
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
