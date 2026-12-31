/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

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
import { describe, expect, it } from 'vitest'

import en from '../../../../i18n/locales/en.json'
import zhTW from '../../../../i18n/locales/zh-TW.json'
import zh from '../../../../i18n/locales/zh.json'
import {
  organizationAuditActionLabelKey,
  organizationAuditActionOptions,
  organizationAuditActionTone,
  organizationAuditTargetTone,
  organizationAuditTargetTypeLabelKey,
  organizationAuditTargetTypeOptions,
  type Translate,
} from '../organization-audit'

const LOCALES: Record<string, Record<string, string>> = {
  en: en.translation,
  zh: zh.translation,
  'zh-TW': zhTW.translation,
}

// Every action type the backend writes (service/organization_audit.go).
const BACKEND_ACTION_TYPES = [
  'organization.create',
  'organization.update',
  'organization.disable',
  'organization.enable',
  'organization.dissolve',
  'organization.quota_adjust',
  'organization.member.add',
  'organization.member.update',
  'organization.member.remove',
  'organization.member.exit',
  'organization.member.account_deleted',
  'organization.member.auto_join',
  'organization.member.key_transfer',
  'organization.member.key_transfer_blocked',
  'organization.member.model_discounts.update',
  'organization.member.model_access.update',
  'organization.member.quota.update',
  'organization.asset_library.create',
  'organization.asset_library.update',
  'organization.asset_library.delete',
  'organization.member.asset_libraries.update',
  'organization.exchange_rate.update',
  'organization.owner.transfer',
  'organization.token.create',
  'organization.token.update',
  'organization.token.delete',
  'organization.token.responsibility_update',
  'organization.invite.create',
  'organization.invite.link_create',
  'organization.invite.resend',
  'organization.invite.reopen',
  'organization.invite.regenerate_link',
  'organization.invite.accept',
  'organization.invite.revoke',
  'organization.billing.repair_failed',
  'organization.join_rule.create',
  'organization.join_rule.delete',
]

// Every target type the backend writes (service/organization_audit.go).
const BACKEND_TARGET_TYPES = [
  'organization',
  'member',
  'token',
  'invite',
  'quota_adjustment',
  'billing_session',
  'join_rule',
  'asset_library',
]

const identityTranslate: Translate = (key) => key

describe('organizationAuditActionLabelKey', () => {
  it('names every action the backend writes with a translated label', () => {
    for (const action of BACKEND_ACTION_TYPES) {
      const labelKey = organizationAuditActionLabelKey(action)
      expect(labelKey).not.toBe(action)
      for (const [locale, messages] of Object.entries(LOCALES)) {
        expect(
          messages[labelKey],
          `${locale} is missing a translation for ${action} (${labelKey})`
        ).toBeTruthy()
      }
    }
  })

  it('offers every action the backend writes in the action filter', () => {
    const values = organizationAuditActionOptions(identityTranslate).map(
      (option) => option.value
    )

    expect(new Set(values)).toEqual(new Set(BACKEND_ACTION_TYPES))
  })

  it('falls back to the raw action for one the frontend does not know', () => {
    expect(organizationAuditActionLabelKey('organization.unknown.action')).toBe(
      'organization.unknown.action'
    )
  })
})

describe('organizationAuditTargetTypeLabelKey', () => {
  it('names every target type the backend writes with a translated label', () => {
    for (const targetType of BACKEND_TARGET_TYPES) {
      const labelKey = organizationAuditTargetTypeLabelKey(targetType)
      expect(labelKey).not.toBe(targetType)
      for (const [locale, messages] of Object.entries(LOCALES)) {
        expect(
          messages[labelKey],
          `${locale} is missing a translation for ${targetType} (${labelKey})`
        ).toBeTruthy()
      }
    }
  })

  it('offers every target type the backend writes in the target filter', () => {
    const values = organizationAuditTargetTypeOptions(identityTranslate).map(
      (option) => option.value
    )

    expect(new Set(values)).toEqual(new Set(BACKEND_TARGET_TYPES))
  })
})

describe('organizationAudit asset library labels', () => {
  it('labels the asset library actions and the member assignment update', () => {
    expect(
      organizationAuditActionLabelKey('organization.asset_library.create')
    ).toBe('Asset Library Created')
    expect(
      organizationAuditActionLabelKey('organization.asset_library.update')
    ).toBe('Asset Library Updated')
    expect(
      organizationAuditActionLabelKey('organization.asset_library.delete')
    ).toBe('Asset Library Deleted')
    expect(
      organizationAuditActionLabelKey(
        'organization.member.asset_libraries.update'
      )
    ).toBe('Member Asset Libraries Updated')
  })

  it('tones asset library actions by what they do', () => {
    expect(
      organizationAuditActionTone('organization.asset_library.create')
    ).toBe('green')
    expect(
      organizationAuditActionTone('organization.asset_library.update')
    ).toBe('orange')
    expect(
      organizationAuditActionTone('organization.asset_library.delete')
    ).toBe('red')
    expect(
      organizationAuditActionTone('organization.member.asset_libraries.update')
    ).toBe('orange')
  })

  it('labels and tones the asset_library target type', () => {
    expect(organizationAuditTargetTypeLabelKey('asset_library')).toBe(
      'Asset Library'
    )
    expect(organizationAuditTargetTone('asset_library')).toBe('purple')
  })
})
