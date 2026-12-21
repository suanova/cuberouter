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
import { Check, Copy } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { formatTimestamp } from '@/lib/format'

import { organizationRoleLabelKey } from '../constants'
import type { OrganizationInviteLink } from '../types'

type OrganizationInviteLinkDialogProps = {
  link: OrganizationInviteLink | null
  onOpenChange: (open: boolean) => void
}

/**
 * The copyable link, its expiry and the warning that it is shown only once.
 *
 * Shared by the regenerate dialog and the invite dialog's link-only result so
 * both places present the raw link the same way.
 */
export function OrganizationInviteLinkPanel(props: {
  link: OrganizationInviteLink
}) {
  const { t } = useTranslation()
  const { copiedText, copyToClipboard } = useCopyToClipboard()
  const link = props.link
  const copied = copiedText === link.invite_url

  return (
    <div className='space-y-4'>
      <div className='space-y-2'>
        <div className='flex flex-col gap-2 sm:flex-row'>
          <Input
            readOnly
            value={link.invite_url}
            aria-label={t('Invitation link')}
            className='font-mono text-xs'
            onFocus={(event) => event.currentTarget.select()}
          />
          <Button
            type='button'
            variant='outline'
            className='shrink-0'
            onClick={() => void copyToClipboard(link.invite_url)}
          >
            {copied ? (
              <Check className='size-4' />
            ) : (
              <Copy className='size-4' />
            )}
            {copied ? t('Copied') : t('Copy Link')}
          </Button>
        </div>
        <p className='text-muted-foreground text-sm'>
          {t(
            'This link is only shown once. Copy it before closing; you can regenerate it again if it is lost.'
          )}
        </p>
      </div>
      <dl className='grid gap-1 text-sm sm:grid-cols-[auto_1fr] sm:gap-x-4'>
        <dt className='text-muted-foreground'>{t('Email')}</dt>
        <dd className='break-all'>{link.target_email}</dd>
        <dt className='text-muted-foreground'>{t('Role')}</dt>
        <dd>{t(organizationRoleLabelKey(link.role))}</dd>
        {link.expired_at > 0 ? (
          <>
            <dt className='text-muted-foreground'>{t('Expires at')}</dt>
            <dd>{formatTimestamp(link.expired_at)}</dd>
          </>
        ) : null}
      </dl>
    </div>
  )
}

/**
 * Shows a freshly regenerated invitation link so the administrator can send it
 * to a recipient whose email never arrived.
 *
 * The link is displayed once — the server only keeps its hash — so the copy
 * button and the warning that the previous link no longer works belong together
 * on this dialog.
 */
export function OrganizationInviteLinkDialog(
  props: OrganizationInviteLinkDialogProps
) {
  const { t } = useTranslation()
  const link = props.link

  return (
    <Dialog
      open={link !== null}
      onOpenChange={props.onOpenChange}
      title={t('Invitation link')}
      description={t(
        'Share this link with the recipient. It only works for the invited email address, and the previous link no longer works.'
      )}
      contentClassName='sm:max-w-xl'
      footer={
        <Button
          type='button'
          variant='outline'
          onClick={() => props.onOpenChange(false)}
        >
          {t('Close')}
        </Button>
      }
    >
      {link ? <OrganizationInviteLinkPanel link={link} /> : null}
    </Dialog>
  )
}
