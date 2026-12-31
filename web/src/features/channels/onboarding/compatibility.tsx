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

import { useMutation } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  type protocolNames,
  protocolLabel,
} from '@/features/models/lib/endpoints'
import { api } from '@/lib/api'

import {
  CHANNEL_TYPE_STUDIO_REVIEW,
  CHANNEL_TYPE_TASK_PLUGIN,
} from '../constants'

type CompatibilityEvidence = {
  reason?: string
  shape_ok?: boolean
  end_event?: string
}

type Protocol = keyof typeof protocolNames
type Check = { endpoint: Protocol; stream: boolean }

const textProtocols = new Set<Protocol>([
  'openai',
  'openai-response',
  'anthropic',
  'gemini',
])

const unsupportedChannels = new Set([
  2,
  5,
  36,
  50,
  51,
  52,
  54,
  55,
  CHANNEL_TYPE_TASK_PLUGIN,
  CHANNEL_TYPE_STUDIO_REVIEW,
])

// Mirror common.IsOpenAIVideoModel. CubeStack also hosts ordinary text models.
function isVideoModel(name: string): boolean {
  if (/minimax-h3-context-ir/i.test(name)) return false
  return /seedance|sora|kling|wan3\.0-video|minimax-h3|happywan/i.test(name)
}

function checksForModel(channel: number, model: string): Check[] {
  if (/rerank/i.test(model)) {
    return [{ endpoint: 'jina-rerank', stream: false }]
  }
  if (channel === 44 || /embed|(?:^|\/)bge-|(?:^|\/)m3e/i.test(model)) {
    return [{ endpoint: 'embeddings', stream: false }]
  }
  if (channel === 38) return [{ endpoint: 'jina-rerank', stream: false }]
  if (/gpt-image|dall-e|seedream|imagen-|^flux[-.]/i.test(model)) {
    return [{ endpoint: 'image-generation', stream: false }]
  }
  // Never generate an image just to check a chat model.
  const checks = [...textProtocols].flatMap((endpoint) => [
    { endpoint, stream: false },
    { endpoint, stream: true },
  ])
  return [...checks, { endpoint: 'openai-response-compact', stream: false }]
}

type Props = {
  channelId: number
  channelType: number
  modelName: string
  upstreamModel?: string
  disabled: boolean
  onState: (label: string) => void
  onDetected?: (protocols: string[]) => void
  onEditPricing?: () => void
}

export function CompatibilitySection(props: Props) {
  const { t } = useTranslation()
  const checks = checksForModel(
    props.channelType,
    props.upstreamModel || props.modelName
  )
  const video =
    isVideoModel(props.modelName) || isVideoModel(props.upstreamModel ?? '')
  const unavailable = video || unsupportedChannels.has(props.channelType)
  const [supported, setSupported] = useState<Map<Protocol, Check[]>>(new Map())
  const [progress, setProgress] = useState<number | null>(null)
  const [failure, setFailure] = useState('')
  const active = useRef<AbortController | null>(null)
  const disabled = props.disabled || !props.channelId || !props.modelName.trim()
  const busy = progress !== null
  const report = useEffectEvent(props.onState)
  const action =
    supported.size || failure ? t('Retest') : t('Test compatibility')
  let status = failure ? t('No protocol confirmed') : t('Not tested')
  if (supported.size) {
    status = t('{{count}} supported protocols', { count: supported.size })
  }
  if (busy) status = t('Testing...')
  useEffect(() => {
    report(unavailable ? t('Not applicable') : status)
  }, [status, t, unavailable])

  // A changed or unsaved configuration must never keep sending queued checks.
  useEffect(
    () => () => {
      active.current?.abort()
    },
    [
      disabled,
      props.channelId,
      props.channelType,
      props.modelName,
      props.upstreamModel,
    ]
  )

  const test = useMutation({
    retry: false,
    mutationFn: async ({
      check,
      signal,
    }: {
      check: Check
      signal: AbortSignal
    }): Promise<CompatibilityEvidence> => {
      const res = await api.post<{
        success: boolean
        data?: CompatibilityEvidence
      }>(
        `/api/channel/test/${props.channelId}`,
        {
          model: props.modelName,
          endpoint_type: check.endpoint,
          stream: check.stream,
        },
        {
          signal,
          skipErrorHandler: true,
          skipBusinessError: true,
          timeout: 90000,
        }
      )
      const evidence = res.data.data
      if (evidence?.reason) return evidence
      if (
        !res.data.success ||
        !evidence?.shape_ok ||
        (check.stream && !evidence.end_event)
      ) {
        return { reason: 'invalid_response' }
      }
      return evidence
    },
  })

  async function run() {
    if (active.current || disabled || unavailable) return
    const controller = new AbortController()
    active.current = controller
    setProgress(0)
    setSupported(new Map())
    setFailure('')
    const found = new Map<Protocol, Check[]>()
    let reason = ''
    try {
      for (const [index, check] of checks.entries()) {
        if (controller.signal.aborted) break
        let evidence: CompatibilityEvidence
        try {
          evidence = await test.mutateAsync({
            check,
            signal: controller.signal,
          })
        } catch (err) {
          let reason = 'connection'
          if (isAxiosError<{ reason?: string }>(err)) {
            if (
              err.code === 'ECONNABORTED' ||
              err.code === 'ETIMEDOUT' ||
              err.response?.status === 504 ||
              err.response?.status === 408
            ) {
              reason = 'timeout'
            } else if (err.response?.status === 429) reason = 'rate_limit'
            else if (err.response?.status === 403) reason = 'permission'
            else reason = err.response?.data?.reason || reason
          }
          evidence = { reason }
        }
        if (controller.signal.aborted) break
        setProgress(index + 1)
        // A server-side mapping can differ from the displayed one. A video
        // model rules out every probe, while an unsupported endpoint does not.
        if (evidence.reason === 'video_model') {
          found.clear()
          reason = evidence.reason
          break
        }
        if (!evidence.reason) {
          const modes = found.get(check.endpoint) ?? []
          found.set(check.endpoint, [...modes, check])
          continue
        }
        if (
          [
            'rate_limit',
            'pricing',
            'auth',
            'permission',
            'channel',
            'model',
            'mapping',
            'override',
          ].includes(evidence.reason)
        ) {
          reason = evidence.reason
          break
        }
        reason ||= evidence.reason
      }
    } finally {
      active.current = null
      setProgress(null)
      if (!controller.signal.aborted) {
        setSupported(found)
        if (found.size) props.onDetected?.([...found.keys()])
        else setFailure(reason || 'invalid_response')
      }
    }
  }

  const reasons: Record<string, string> = {
    pricing: t('Check the model price and billing rules before retrying.'),
    rate_limit: t('Upstream rate limit reached. Wait before retrying.'),
    auth: t('Check the channel key and upstream access permissions.'),
    permission: t('You need permission to test this channel.'),
    model: t('This model is missing from the saved channel.'),
    mapping: t('Check the model mapping for invalid names or cycles.'),
    timeout: t('The test timed out. Check upstream availability.'),
    unsupported: t('This test is unavailable for this channel or endpoint.'),
    video_model: t('Video models require a task-specific test.'),
    incomplete: t('The stream ended without a valid completion event.'),
    invalid_response: t('The response did not match the requested protocol.'),
    not_found: t('Check the upstream endpoint and mapped model name.'),
    rejected: t(
      'Upstream rejected the request. Check the model and parameters.'
    ),
    upstream: t('The upstream service returned an error.'),
    conversion: t('The channel could not convert this request.'),
    override: t('Check the channel parameter and header overrides.'),
    connection: t('Connection failed. Check the channel URL and network.'),
    channel: t('Could not load or test the saved channel.'),
  }
  if (unavailable) {
    return (
      <p className='text-muted-foreground text-sm'>
        {video
          ? reasons.video_model
          : t('This channel requires a task-specific test.')}
      </p>
    )
  }

  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap items-center gap-3'>
        <Button
          type='button'
          size='sm'
          disabled={disabled || busy}
          onClick={() => void run()}
        >
          {busy ? t('Testing...') : action}
        </Button>
        {busy ? (
          <>
            <span role='status' className='text-muted-foreground text-xs'>
              {progress} / {checks.length}
            </span>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => active.current?.abort()}
            >
              {t('Stop testing')}
            </Button>
          </>
        ) : (
          <span className='text-muted-foreground text-xs'>
            {disabled
              ? t('Save the channel and pending changes before testing.')
              : t('Up to {{count}} requests. Upstream charges may apply.', {
                  count: checks.length,
                })}
          </span>
        )}
      </div>
      {supported.size > 0 && (
        <div role='status' className='flex flex-wrap items-center gap-2'>
          <span className='text-sm font-medium'>
            {t('Protocols supported through this gateway')}
          </span>
          {Array.from(supported, ([endpoint, modes]) => (
            <Badge
              key={endpoint}
              variant='secondary'
              className='whitespace-normal'
            >
              {protocolLabel(endpoint, t)}
              {textProtocols.has(endpoint) &&
                modes.length === 1 &&
                (modes[0].stream ? t('Streaming') : t('Non-streaming'))}
            </Badge>
          ))}
        </div>
      )}
      {failure && (
        <div role='alert' className='flex flex-wrap items-center gap-2 text-sm'>
          {reasons[failure] ?? t('No protocol confirmed')}
          {failure === 'pricing' && props.onEditPricing && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={props.onEditPricing}
            >
              {t('Edit pricing')}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
