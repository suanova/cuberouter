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
import { zodResolver } from '@hookform/resolvers/zod'
import { Loader2, Plus } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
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
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatTimestamp } from '@/lib/format'
import { getServerErrorPayload } from '@/lib/server-error-message'

import {
  createOrganizationAssetLibrary,
  deleteOrganizationAssetLibrary,
  listOrganizationAssetLibraries,
  updateOrganizationAssetLibrary,
} from '../api'
import { useOrganizationResourceSection } from '../hooks/use-organization-paged-query'
import type { OrganizationSurface } from '../lib/organization-surface'
import type {
  OrganizationAssetLibrary,
  OrganizationAssetLibraryInput,
} from '../types'
import { useOrganizationSurface } from './organization-page-provider'
import {
  OrganizationSection,
  OrganizationSectionRefresh,
} from './organization-section'

const DEFAULT_PROJECT_NAME = 'default'
const DEFAULT_ENDPOINT = 'https://ark.cn-beijing.volcengineapi.com'
const DEFAULT_REGION = 'cn-beijing'
const DEFAULT_QPS = 8

const LIBRARY_ID_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/

const assetLibraryFormSchema = z.object({
  library_id: z.string(),
  access_key: z.string(),
  secret_key: z.string(),
  project_name: z.string(),
  endpoint: z.string(),
  region: z.string(),
  qps: z.string(),
})

type AssetLibraryFormValues = z.infer<typeof assetLibraryFormSchema>

type AssetLibraryEditorState =
  | { mode: 'create' }
  | { mode: 'edit'; library: OrganizationAssetLibrary }

type OrganizationAssetLibrariesSectionProps = {
  organizationId: number
  /** The caller holds `can_manage_organization_asset_libraries`. */
  canManage: boolean
  /** The organization cannot be written to (disabled, dissolved or read-only). */
  readOnly: boolean
  /** Reload the detail payload after a write that changed it. */
  onUpdated: () => Promise<unknown> | unknown
  /** Leaves the page when the backend refuses the read. */
  onForbidden: () => void
}

function buildAssetLibrarySchema(
  mode: AssetLibraryEditorState['mode'],
  t: (key: string) => string
) {
  return assetLibraryFormSchema.superRefine((values, ctx) => {
    if (mode === 'create') {
      const libraryId = values.library_id.trim()
      if (!libraryId) {
        ctx.addIssue({
          code: 'custom',
          path: ['library_id'],
          message: t('Library ID is required'),
        })
      } else if (libraryId === 'ark') {
        ctx.addIssue({
          code: 'custom',
          path: ['library_id'],
          message: t('The library ID "ark" is reserved'),
        })
      } else if (!LIBRARY_ID_PATTERN.test(libraryId)) {
        ctx.addIssue({
          code: 'custom',
          path: ['library_id'],
          message: t(
            'Use lowercase letters, digits, underscores or hyphens, starting with a letter or digit.'
          ),
        })
      }
      if (values.access_key.trim() === '') {
        ctx.addIssue({
          code: 'custom',
          path: ['access_key'],
          message: t('Access key is required'),
        })
      }
      if (values.secret_key.trim() === '') {
        ctx.addIssue({
          code: 'custom',
          path: ['secret_key'],
          message: t('Secret key is required'),
        })
      }
    } else {
      const hasAccessKey = values.access_key.trim() !== ''
      const hasSecretKey = values.secret_key.trim() !== ''
      if (hasAccessKey !== hasSecretKey) {
        ctx.addIssue({
          code: 'custom',
          path: ['access_key'],
          message: t(
            'Provide both Access Key and Secret Key, or leave both blank.'
          ),
        })
      }
    }

    const endpoint = values.endpoint.trim()
    if (endpoint !== '') {
      let validEndpoint = false
      try {
        validEndpoint = new URL(endpoint).protocol === 'https:'
      } catch {
        validEndpoint = false
      }
      if (!validEndpoint) {
        ctx.addIssue({
          code: 'custom',
          path: ['endpoint'],
          message: t('Endpoint must be a valid https URL'),
        })
      }
    }

    const qps = values.qps.trim()
    if (qps !== '' && (!/^\d+$/.test(qps) || Number(qps) <= 0)) {
      ctx.addIssue({
        code: 'custom',
        path: ['qps'],
        message: t('QPS must be a positive integer'),
      })
    }
  })
}

function assetLibraryFormValues(
  library: OrganizationAssetLibrary | null
): AssetLibraryFormValues {
  return {
    library_id: library?.library_id ?? '',
    access_key: '',
    secret_key: '',
    project_name: library?.project_name || DEFAULT_PROJECT_NAME,
    endpoint: library?.endpoint || DEFAULT_ENDPOINT,
    region: library?.region || DEFAULT_REGION,
    qps: String(library && library.qps > 0 ? library.qps : DEFAULT_QPS),
  }
}

function assetLibraryPayload(
  values: AssetLibraryFormValues,
  mode: AssetLibraryEditorState['mode']
): OrganizationAssetLibraryInput {
  const payload: OrganizationAssetLibraryInput = {
    project_name: values.project_name.trim(),
    endpoint: values.endpoint.trim(),
    region: values.region.trim(),
  }
  const qps = values.qps.trim()
  if (qps !== '') payload.qps = Number(qps)
  if (mode === 'create') payload.library_id = values.library_id.trim()

  const accessKey = values.access_key.trim()
  const secretKey = values.secret_key.trim()
  if (accessKey !== '' || secretKey !== '') {
    payload.access_key = accessKey
    payload.secret_key = secretKey
  }
  return payload
}

function apiErrorMessage(error: unknown, fallback: string): string {
  const payload = getServerErrorPayload(error)
  const message = typeof payload?.message === 'string' ? payload.message : ''
  return message || fallback
}

/**
 * The organization's Volcengine Ark asset libraries.
 *
 * Members can only reach an asset library after an administrator configures it
 * here and assigns it to them, so this page is also where the organization
 * keeps the Ark account and project that its video generation already uses.
 * Credentials are write-only: the list shows the masked forms the backend
 * returns, and editing leaves the stored pair alone unless both keys are
 * supplied again.
 */
export function OrganizationAssetLibrariesSection(
  props: OrganizationAssetLibrariesSectionProps
) {
  const { t } = useTranslation()
  const surface = useOrganizationSurface()
  const canWrite = props.canManage && !props.readOnly
  const [editor, setEditor] = useState<AssetLibraryEditorState | null>(null)
  const [pendingDelete, setPendingDelete] =
    useState<OrganizationAssetLibrary | null>(null)
  const [pendingForceDelete, setPendingForceDelete] =
    useState<OrganizationAssetLibrary | null>(null)
  const [isDeleting, setIsDeleting] = useState(false)

  const librariesQuery = useOrganizationResourceSection<{
    items: OrganizationAssetLibrary[]
  }>({
    surface,
    organizationId: props.organizationId,
    resource: 'asset-libraries',
    params: {},
    query: () => listOrganizationAssetLibraries(surface, props.organizationId),
    onForbidden: props.onForbidden,
  })
  const libraries = librariesQuery.data?.items ?? []
  const loadFailed =
    !librariesQuery.isLoading && librariesQuery.data === undefined

  const refresh = () => {
    librariesQuery.refetch()
    void props.onUpdated()
  }

  const deleteLibrary = async (
    library: OrganizationAssetLibrary,
    force: boolean
  ) => {
    setIsDeleting(true)
    try {
      const result = await deleteOrganizationAssetLibrary(
        surface,
        props.organizationId,
        library.library_id,
        force
      )
      if (!result.success) {
        toast.error(result.message || t('Failed to delete the asset library'))
        return
      }
      toast.success(t('Asset library deleted'))
      setPendingDelete(null)
      setPendingForceDelete(null)
      refresh()
    } catch (error) {
      const status = (error as { response?: { status?: number } })?.response
        ?.status
      if (!force && status === 409) {
        setPendingDelete(null)
        setPendingForceDelete(library)
        return
      }
      toast.error(
        apiErrorMessage(error, t('Failed to delete the asset library'))
      )
    } finally {
      setIsDeleting(false)
    }
  }

  return (
    <OrganizationSection
      icon='asset-libraries'
      title={t('Asset Libraries')}
      description={t(
        'Volcengine Ark asset libraries organization members can use for video generation.'
      )}
      count={
        librariesQuery.isLoading || loadFailed ? undefined : libraries.length
      }
      actions={
        <div className='flex items-center gap-2'>
          <OrganizationSectionRefresh
            onClick={() => librariesQuery.refetch()}
            isFetching={librariesQuery.isFetching}
          />
          {canWrite ? (
            <Button size='sm' onClick={() => setEditor({ mode: 'create' })}>
              <Plus data-icon='inline-start' />
              {t('Add asset library')}
            </Button>
          ) : null}
        </div>
      }
      scroll
    >
      <div className='space-y-4'>
        <Alert>
          <AlertTitle>
            {t('Credentials must match your Volcengine account')}
          </AlertTitle>
          <AlertDescription>
            {t(
              'Access Key and Secret Key must belong to the same Volcengine account used for video generation by organization members, and Project Name must match a project the upstream API key can access. A mismatch still allows uploads, but video generation reports that the asset does not exist. This is not verified automatically.'
            )}
          </AlertDescription>
        </Alert>

        {librariesQuery.isLoading ? <Skeleton className='h-32 w-full' /> : null}

        {loadFailed ? (
          <Alert variant='destructive'>
            <AlertDescription>
              {t('Failed to load asset libraries.')}
            </AlertDescription>
          </Alert>
        ) : null}

        {!librariesQuery.isLoading && !loadFailed && libraries.length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('No asset libraries configured.')}
          </p>
        ) : null}

        {!librariesQuery.isLoading && !loadFailed && libraries.length > 0 ? (
          <div className='rounded-lg border'>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('Library ID')}</TableHead>
                  <TableHead>{t('Project Name')}</TableHead>
                  <TableHead>{t('Endpoint')}</TableHead>
                  <TableHead>{t('Region')}</TableHead>
                  <TableHead>{t('QPS')}</TableHead>
                  <TableHead>{t('Access Key')}</TableHead>
                  <TableHead>{t('Secret Key')}</TableHead>
                  <TableHead>{t('Updated At')}</TableHead>
                  {canWrite ? (
                    <TableHead>
                      <span className='sr-only'>{t('Actions')}</span>
                    </TableHead>
                  ) : null}
                </TableRow>
              </TableHeader>
              <TableBody>
                {libraries.map((library) => (
                  <TableRow key={library.library_id}>
                    <TableCell className='font-medium'>
                      {library.library_id}
                    </TableCell>
                    <TableCell>{library.project_name}</TableCell>
                    <TableCell className='text-muted-foreground'>
                      {library.endpoint}
                    </TableCell>
                    <TableCell>{library.region}</TableCell>
                    <TableCell>{library.qps}</TableCell>
                    <TableCell className='font-mono text-xs'>
                      {library.access_key_masked}
                    </TableCell>
                    <TableCell className='font-mono text-xs'>
                      {library.secret_key_masked}
                    </TableCell>
                    <TableCell className='text-muted-foreground'>
                      {formatTimestamp(library.updated_at)}
                    </TableCell>
                    {canWrite ? (
                      <TableCell>
                        <div className='flex items-center justify-end gap-1'>
                          <Button
                            variant='ghost'
                            size='sm'
                            onClick={() => setEditor({ mode: 'edit', library })}
                          >
                            {t('Edit')}
                          </Button>
                          <Button
                            variant='ghost'
                            size='sm'
                            className='text-destructive'
                            onClick={() => setPendingDelete(library)}
                          >
                            {t('Delete')}
                          </Button>
                        </div>
                      </TableCell>
                    ) : null}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : null}
      </div>

      {editor ? (
        <AssetLibraryEditorDialog
          key={
            editor.mode === 'edit'
              ? `edit:${editor.library.library_id}`
              : 'create'
          }
          state={editor}
          surface={surface}
          organizationId={props.organizationId}
          onSaved={refresh}
          onClose={() => setEditor(null)}
        />
      ) : null}

      <ConfirmDialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open && !isDeleting) setPendingDelete(null)
        }}
        title={t('Delete asset library')}
        desc={t(
          "{{library}} will be removed from this organization and cleared from every member's assignment.",
          { library: pendingDelete?.library_id ?? '' }
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={isDeleting}
        handleConfirm={() => {
          if (pendingDelete) void deleteLibrary(pendingDelete, false)
        }}
      />

      <ConfirmDialog
        open={pendingForceDelete !== null}
        onOpenChange={(open) => {
          if (!open && !isDeleting) setPendingForceDelete(null)
        }}
        title={t('Force delete asset library')}
        desc={t(
          '{{library}} still has assets. Force delete makes those assets unreachable and cannot be undone. The library ID cannot be reused.',
          { library: pendingForceDelete?.library_id ?? '' }
        )}
        confirmText={t('Force delete')}
        destructive
        isLoading={isDeleting}
        handleConfirm={() => {
          if (pendingForceDelete) {
            void deleteLibrary(pendingForceDelete, true)
          }
        }}
      />
    </OrganizationSection>
  )
}

type AssetLibraryEditorDialogProps = {
  state: AssetLibraryEditorState
  surface: OrganizationSurface
  organizationId: number
  onSaved: () => void
  onClose: () => void
}

function AssetLibraryEditorDialog(props: AssetLibraryEditorDialogProps) {
  const { t } = useTranslation()
  const mode = props.state.mode
  const editing = props.state.mode === 'edit' ? props.state.library : null
  const [submitError, setSubmitError] = useState<string | null>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const schema = useMemo(() => buildAssetLibrarySchema(mode, t), [mode, t])
  const form = useForm<AssetLibraryFormValues>({
    resolver: zodResolver(schema),
    defaultValues: assetLibraryFormValues(editing),
  })
  const formId =
    mode === 'edit'
      ? `organization-asset-library-form-${editing?.library_id ?? ''}`
      : 'organization-asset-library-form-create'

  const onSubmit = async (values: AssetLibraryFormValues) => {
    setIsSubmitting(true)
    setSubmitError(null)
    const payload = assetLibraryPayload(values, mode)
    try {
      const result = editing
        ? await updateOrganizationAssetLibrary(
            props.surface,
            props.organizationId,
            editing.library_id,
            payload
          )
        : await createOrganizationAssetLibrary(
            props.surface,
            props.organizationId,
            payload
          )
      if (!result.success) {
        setSubmitError(result.message || t('Failed to save the asset library'))
        return
      }
      toast.success(
        editing ? t('Asset library updated') : t('Asset library created')
      )
      props.onSaved()
      props.onClose()
    } catch (error) {
      setSubmitError(
        apiErrorMessage(error, t('Failed to save the asset library'))
      )
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !isSubmitting) props.onClose()
      }}
      title={editing ? t('Edit asset library') : t('Add asset library')}
      description={
        editing
          ? `${t('Leave both credentials blank to keep the stored ones, or fill both to replace them.')} ${t('Changing the endpoint requires re-entering both credentials.')}`
          : t(
              'Configure credentials and Ark project settings for this library.'
            )
      }
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={props.onClose}
            disabled={isSubmitting}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={formId} disabled={isSubmitting}>
            {isSubmitting ? <Loader2 className='animate-spin' /> : null}
            {isSubmitting ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={formId}
          onSubmit={form.handleSubmit(onSubmit)}
          className='space-y-4'
        >
          {submitError ? (
            <p className='text-destructive text-sm' role='alert'>
              {submitError}
            </p>
          ) : null}

          <div className='grid items-start gap-4 sm:grid-cols-2'>
            <FormField
              control={form.control}
              name='library_id'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Library ID')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder='wumi-ark'
                      autoComplete='off'
                      {...field}
                      disabled={Boolean(editing) || isSubmitting}
                    />
                  </FormControl>
                  <FormDescription>
                    {editing
                      ? t('The library ID cannot be changed.')
                      : t(
                          'Lowercase letters, digits, underscores or hyphens; starts with a letter or digit.'
                        )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='project_name'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Project Name')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={DEFAULT_PROJECT_NAME}
                      autoComplete='off'
                      {...field}
                      disabled={isSubmitting}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Must match a project the upstream API key can access.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='access_key'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Access Key')}</FormLabel>
                  <FormControl>
                    <Input
                      autoComplete='off'
                      {...field}
                      disabled={isSubmitting}
                    />
                  </FormControl>
                  <FormDescription>
                    {editing
                      ? t(
                          'Leave both Access Key and Secret Key blank to keep the current credentials, or fill both to replace them.'
                        )
                      : t(
                          'Must belong to the Volcengine account used for video generation.'
                        )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='secret_key'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Secret Key')}</FormLabel>
                  <FormControl>
                    <Input
                      type='password'
                      autoComplete='new-password'
                      {...field}
                      disabled={isSubmitting}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='endpoint'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Endpoint')}</FormLabel>
                  <FormControl>
                    <Input
                      type='url'
                      placeholder={DEFAULT_ENDPOINT}
                      autoComplete='off'
                      {...field}
                      disabled={isSubmitting}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Must be a valid https URL.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='region'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Region')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={DEFAULT_REGION}
                      autoComplete='off'
                      {...field}
                      disabled={isSubmitting}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='qps'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('QPS')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={1}
                      placeholder={String(DEFAULT_QPS)}
                      {...field}
                      disabled={isSubmitting}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Positive integer. The default is 8.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
        </form>
      </Form>
    </Dialog>
  )
}
