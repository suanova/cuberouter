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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { getServerErrorPayload } from '@/lib/server-error-message'
import { getAccountContextCacheKey } from '@/stores/account-context-store'

import {
  getOrganizationMemberAssetLibraries,
  updateOrganizationMemberAssetLibraries,
} from '../api'
import type { OrganizationMemberRow } from '../types'
import { useOrganizationSurface } from './organization-page-provider'

/**
 * Which organization asset libraries one member may use.
 *
 * The assignment is a full replacement: every box that is not checked when the
 * operator saves is removed, so clearing the whole list revokes the member's
 * access to every organization asset library. Saving stays unavailable until
 * the current assignment has been read, because writing over a record this
 * dialog never loaded would clear libraries the operator was never shown.
 */
export function OrganizationMemberAssetLibrariesDialog(props: {
  organizationId: number
  /** The row whose assignment is being edited; null while the dialog is closed. */
  member: OrganizationMemberRow | null
  /** The caller may change the member's asset library assignment. */
  canManage: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const surface = useOrganizationSurface()
  const queryClient = useQueryClient()
  const member = props.member
  const [draftIds, setDraftIds] = useState<string[] | null>(null)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [isSaving, setIsSaving] = useState(false)

  const assignmentQueryKey = [
    'organization-member-asset-libraries',
    surface,
    props.organizationId,
    member?.user_id,
    getAccountContextCacheKey(),
  ]
  const assignmentQuery = useQuery({
    queryKey: assignmentQueryKey,
    queryFn: () =>
      getOrganizationMemberAssetLibraries(
        surface,
        props.organizationId,
        member?.user_id ?? 0
      ),
    enabled: member !== null,
  })

  // The dialog stays mounted between visits and only loses the row it holds,
  // so edits left over from the previous member must not leak into the next.
  useEffect(() => {
    setDraftIds(null)
    setSaveError(null)
  }, [member])

  if (!member) return null

  const stored = assignmentQuery.data ?? {
    library_ids: [],
    available: [],
  }
  const selection = draftIds ?? stored.library_ids
  const ready =
    !assignmentQuery.isLoading &&
    !assignmentQuery.isError &&
    !assignmentQuery.isFetching
  const canSave = props.canManage && ready && !isSaving

  const toggleLibrary = (libraryId: string, checked: boolean) => {
    const next = new Set(selection)
    if (checked) next.add(libraryId)
    else next.delete(libraryId)
    // Keep the selection in the picker's order so the same set is saved in the
    // same order however the operator ticked the boxes.
    setDraftIds(
      stored.available
        .filter((library) => next.has(library.library_id))
        .map((library) => library.library_id)
    )
    setSaveError(null)
  }

  const save = async () => {
    setIsSaving(true)
    setSaveError(null)
    try {
      const result = await updateOrganizationMemberAssetLibraries(
        surface,
        props.organizationId,
        member.user_id,
        selection
      )
      if (!result.success) {
        setSaveError(
          result.message || t('Failed to save the asset library assignment')
        )
        return
      }
      // Keep the record in cache as saved and re-read the server, so reopening
      // within the app's stale window does not show the pre-save assignment.
      queryClient.setQueryData(assignmentQueryKey, {
        library_ids: selection,
        available: stored.available,
      })
      void queryClient.invalidateQueries({ queryKey: assignmentQueryKey })
      toast.success(t('Member asset libraries updated'))
      props.onOpenChange(false)
    } catch (error) {
      const payload = getServerErrorPayload(error)
      const message =
        typeof payload?.message === 'string' ? payload.message : ''
      setSaveError(message || t('Failed to save the asset library assignment'))
    } finally {
      setIsSaving(false)
    }
  }

  const renderOptions = () => {
    if (assignmentQuery.isLoading) {
      return <p className='text-muted-foreground text-sm'>{t('Loading')}</p>
    }
    if (assignmentQuery.isError) {
      return <p className='text-destructive text-sm'>{t('Failed to load')}</p>
    }
    if (stored.available.length === 0) {
      return (
        <p className='text-muted-foreground text-sm'>
          {t('No asset libraries configured.')}
        </p>
      )
    }
    return (
      <div className='space-y-2'>
        {stored.available.map((library) => {
          const checkboxId = `organization-member-asset-library-${library.library_id}`
          return (
            <div
              key={library.library_id}
              className='flex items-start gap-3 rounded-lg border p-3'
            >
              <Checkbox
                id={checkboxId}
                aria-label={library.library_id}
                checked={selection.includes(library.library_id)}
                onCheckedChange={(checked) =>
                  toggleLibrary(library.library_id, checked === true)
                }
                disabled={isSaving || !props.canManage}
              />
              <div className='min-w-0 space-y-0.5'>
                <Label htmlFor={checkboxId} className='text-sm font-medium'>
                  {library.library_id}
                </Label>
                <p className='text-muted-foreground truncate text-xs'>
                  {library.project_name}
                </p>
              </div>
            </div>
          )
        })}
      </div>
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onOpenChange(false)
      }}
      title={t('Asset Libraries')}
      description={t(
        'Choose the organization asset libraries this member may use. Clear the selection to revoke access to all asset libraries.'
      )}
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={isSaving}
          >
            {t('Cancel')}
          </Button>
          <Button type='button' onClick={() => void save()} disabled={!canSave}>
            {isSaving ? <Loader2 className='animate-spin' /> : null}
            {isSaving ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      <dl className='grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm'>
        <dt className='text-muted-foreground'>{t('Username')}</dt>
        <dd className='truncate'>{member.username || '-'}</dd>
        <dt className='text-muted-foreground'>{t('Email')}</dt>
        <dd className='truncate'>{member.email || '-'}</dd>
      </dl>

      {saveError ? (
        <p className='text-destructive text-sm' role='alert'>
          {saveError}
        </p>
      ) : null}

      {renderOptions()}
    </Dialog>
  )
}
