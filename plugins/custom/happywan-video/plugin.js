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

export const meta = {
  apiVersion: 1,
  key: "happywan-video",
  name: "Bailian HappyWan Video",
  icon: "Qwen.Color",
  description: {
    en: "HappyWan all-in-one reference video generation on an Alibaba Cloud Bailian MaaS workspace (text-to-video, first/last-frame image-to-video, multimodal reference-to-video, video edit and extend).",
    zh: "阿里云百炼工作空间的 HappyWan 全能参考视频生成（文生视频、首尾帧图生视频、多模态参考生视频、视频编辑与视频延长）。",
  },
  version: "1.0.0",
  author: { name: "Wei Liu" },
  models: ["happywan-a", "happywan-prime-a"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: {
      type: "number",
      unit: "second",
      description: {
        en: "Upstream billed seconds: output video seconds plus reference-video input seconds.",
        zh: "上游计费总秒数（输出视频秒数 + 参考视频输入秒数）。",
      },
    },
    input_seconds: {
      type: "number",
      unit: "second",
      description: {
        en: "Reference-video input seconds billed by upstream.",
        zh: "上游计费的参考视频输入秒数。",
      },
    },
    output_seconds: {
      type: "number",
      unit: "second",
      description: {
        en: "Output video seconds billed by upstream.",
        zh: "上游计费的输出视频秒数。",
      },
    },
    resolution_tier: {
      enum: ["480P", "720P", "1080P", "4K"],
      description: {
        en: "Output resolution tier billed by upstream.",
        zh: "计费命中的输出分辨率档位。",
      },
    },
    dynamic_range: {
      enum: ["sdr", "hdr"],
      description: {
        en: "Output dynamic range billed by upstream (HDR is available at 4K only).",
        zh: "计费命中的输出动态范围（HDR 仅在 4K 档位可用）。",
      },
    },
  },
  usageExamples: [
    {
      label: "480P · 5s",
      facts: { seconds: 5, input_seconds: 0, output_seconds: 5, resolution_tier: "480P", dynamic_range: "sdr" },
    },
    {
      label: "1080P · 10s",
      facts: { seconds: 10, input_seconds: 0, output_seconds: 10, resolution_tier: "1080P", dynamic_range: "sdr" },
    },
    {
      label: "4K · 5s",
      facts: { seconds: 5, input_seconds: 0, output_seconds: 5, resolution_tier: "4K", dynamic_range: "sdr" },
    },
    {
      label: "4K HDR · 5s",
      facts: { seconds: 5, input_seconds: 0, output_seconds: 5, resolution_tier: "4K", dynamic_range: "hdr" },
    },
    {
      label: "4K · 5s + 3s reference video",
      facts: { seconds: 8, input_seconds: 3, output_seconds: 5, resolution_tier: "4K", dynamic_range: "sdr" },
    },
  ],
};

// 上游 = 阿里云百炼 MaaS 工作空间（{WorkspaceId}.cn-beijing.maas.aliyuncs.com）的
// DashScope 视频合成接口：提交 POST /api/v1/services/aigc/video-generation/video-synthesis
// （必须带 X-DashScope-Async: enable），查询 GET /api/v1/tasks/{task_id}。
// 文档：https://help.aliyun.com/zh/model-studio/happywan-video-generation-api-reference
const SUBMIT_PATH = "/api/v1/services/aigc/video-generation/video-synthesis";
const TASKS_PATH = "/api/v1/tasks/";

// 参数口径来自上游文档：duration 为 2~45 秒整数（-1 为智能时长，仅视频编辑必填）；
// resolution 出 480P/720P/1080P/4K（4K 仅 happywan-prime），dynamic_range hdr 仅在
// 4K 下可用。缺省分辨率显式下发 720P：上游缺省 1080P，而站点计费缺省档是 720P，
// 不下发会按 720p 收费却出 1080p 片。
const MIN_DURATION = 2;
const MAX_DURATION = 45;
const AUTO_DURATION = -1;
const DEFAULT_DURATION = 5;
const DEFAULT_RESOLUTION = "720P";
const DEFAULT_DYNAMIC_RANGE = "sdr";
const RESOLUTIONS = ["480P", "720P", "1080P", "4K"];
const RATIOS = ["21:9", "16:9", "4:3", "1:1", "3:4", "9:16"];
const RATIO_4K = ["UHD", "DCI"];
const RATIO_ADAPTIVE = "adaptive";
const TASK_TYPES = ["auto", "reference", "edit", "extend"];

// media 类型与数量上限（上游文档）：首帧/尾帧各 1；参考图 50、参考视频 10、
// 参考音频 10；全模态参考合计最多 70 份素材。
const MEDIA_LIMITS = {
  first_frame: 1,
  last_frame: 1,
  reference_image: 50,
  reference_video: 10,
  reference_audio: 10,
};
const MAX_MEDIA = 70;
// 首/尾帧模式与多模态参考互斥（上游约束）。
const FRAME_MEDIA_TYPES = ["first_frame", "last_frame"];
const REFERENCE_MEDIA_TYPES = ["reference_image", "reference_video", "reference_audio"];

function trimmed(value) {
  if (value === undefined || value === null) return "";
  return String(value).trim();
}

function asObject(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  return value;
}

function supports4K(model) {
  return trimmed(model).toLowerCase().startsWith("happywan-prime");
}

// 分辨率归一：档位字面量直接命中；尺寸写法（1920x1080 / 3840*2160）按长边归档，
// 与站点视频按秒表的档位归一规则一致。无法识别直接拒绝——绝不让"上游出的档位"
// 与"计费的档位"出现分歧。
function outboundResolution(request, metadata, model) {
  const raw = trimmed(metadata.resolution) || trimmed(request.resolution) || trimmed(request.size);
  if (!raw) return DEFAULT_RESOLUTION;
  const normalized = normalizeResolution(raw);
  if (!normalized) {
    throw new Error(
      "unsupported resolution " +
        raw +
        "; HappyWan supports 480P, 720P, 1080P" +
        (supports4K(model) ? " or 4K" : ""),
    );
  }
  if (normalized === "4K" && !supports4K(model)) {
    throw new Error("resolution 4K is only supported by happywan-prime");
  }
  return normalized;
}

function normalizeResolution(raw) {
  const normalized = String(raw || "").trim().toUpperCase();
  if (RESOLUTIONS.indexOf(normalized) >= 0) return normalized;
  if (normalized === "2160P") return "4K";
  const size = normalized.match(/^(\d{2,5})\s*[*X×]\s*(\d{2,5})$/);
  if (!size) return "";
  const longSide = Math.max(Number(size[1]), Number(size[2]));
  if (longSide >= 3840) return "4K";
  if (longSide >= 1920) return "1080P";
  if (longSide >= 1280) return "720P";
  if (longSide >= 640) return "480P";
  return "";
}

function outboundDynamicRange(metadata, resolution) {
  const raw = trimmed(metadata.dynamic_range).toLowerCase();
  if (!raw) return DEFAULT_DYNAMIC_RANGE;
  if (raw !== "sdr" && raw !== "hdr") {
    throw new Error("dynamic_range must be sdr or hdr");
  }
  if (raw === "hdr" && resolution !== "4K") {
    throw new Error("dynamic_range hdr requires resolution 4K");
  }
  return raw;
}

function outboundTaskType(metadata) {
  const raw = trimmed(metadata.reference_task_type).toLowerCase() || "auto";
  if (TASK_TYPES.indexOf(raw) < 0) {
    throw new Error("reference_task_type must be one of " + TASK_TYPES.join(", "));
  }
  return raw;
}

function optionalBoolean(metadata, key) {
  const value = metadata[key];
  if (value === undefined || value === null) return undefined;
  if (typeof value !== "boolean") {
    throw new Error("metadata." + key + " must be a boolean");
  }
  return value;
}

function outboundFormat(metadata, resolution) {
  const format = trimmed(metadata.output_format).toLowerCase();
  if (!format) return "";
  if (format !== "mp4" && format !== "mov") {
    throw new Error("output_format must be mp4 or mov");
  }
  if (resolution === "4K" && format === "mov") {
    throw new Error("output_format mov is not supported for 4K");
  }
  return format;
}

// 素材来源：metadata.media 是完整直通口（reference_video / reference_audio 只能
// 由此下发）；否则按 images/image/input_reference 的图数推导：
// 1 张 = 首帧、2 张 = 首尾帧、3 张及以上 = 参考图（与网关 Go 适配器一致）。
function buildMedia(request, metadata) {
  const declared = metadata.media;
  if (declared !== undefined) {
    if (!Array.isArray(declared) || declared.length === 0) {
      throw new Error("metadata.media must be a non-empty array");
    }
    const items = [];
    for (const raw of declared) {
      const item = asObject(raw);
      const type = trimmed(item && item.type);
      const url = trimmed(item && item.url);
      if (!item || !MEDIA_LIMITS[type] || !url) {
        throw new Error(
          "metadata.media entries must be {type, url} with type one of " +
            Object.keys(MEDIA_LIMITS).join(", "),
        );
      }
      items.push({ type: type, url: url });
    }
    return items;
  }

  const sources = [];
  const single = trimmed(request.image);
  if (single) sources.push(single);
  if (Array.isArray(request.images)) {
    for (const image of request.images) {
      const url = trimmed(image);
      if (url) sources.push(url);
    }
  }
  if (sources.length === 0) {
    const reference = trimmed(request.input_reference);
    if (reference) sources.push(reference);
  }
  const media = [];
  for (let index = 0; index < sources.length; index++) {
    let type = "reference_image";
    if (sources.length === 1) type = "first_frame";
    else if (sources.length === 2) type = index === 0 ? "first_frame" : "last_frame";
    media.push({ type: type, url: sources[index] });
  }
  return media;
}

function validateMedia(media, taskType) {
  const counts = {};
  for (const item of media) {
    counts[item.type] = (counts[item.type] || 0) + 1;
    if (counts[item.type] > MEDIA_LIMITS[item.type]) {
      throw new Error("too many " + item.type + " media entries (max " + MEDIA_LIMITS[item.type] + ")");
    }
  }
  if (media.length > MAX_MEDIA) {
    throw new Error("too many media entries (max " + MAX_MEDIA + ")");
  }
  const hasFrames = FRAME_MEDIA_TYPES.some(function (type) {
    return counts[type] > 0;
  });
  const hasReferences = REFERENCE_MEDIA_TYPES.some(function (type) {
    return counts[type] > 0;
  });
  if (hasFrames && hasReferences) {
    throw new Error("first_frame/last_frame cannot be mixed with reference_* media");
  }
  if (hasFrames && taskType !== "auto") {
    throw new Error("first_frame/last_frame media require reference_task_type auto");
  }
  if (taskType === "reference" && media.length === 0) {
    throw new Error("reference tasks require at least one media entry");
  }
  if (taskType === "edit") {
    if (!counts.reference_video) {
      throw new Error("edit tasks require at least one reference_video");
    }
  }
  if (taskType === "extend") {
    const onlyVideo = media.length > 0 &&
      Object.keys(counts).every(function (type) {
        return type === "reference_video";
      });
    if (!onlyVideo) {
      throw new Error("extend tasks accept reference_video media only");
    }
  }
}

function outboundRatio(request, metadata, taskType, hasFrames, resolution) {
  const raw = trimmed(metadata.ratio) || trimmed(request.ratio);
  let ratio = RATIO_ADAPTIVE;
  if (raw) {
    if (raw.toLowerCase() === RATIO_ADAPTIVE) {
      ratio = RATIO_ADAPTIVE;
    } else if (RATIOS.indexOf(raw) >= 0) {
      ratio = raw;
    } else {
      const upper = raw.toUpperCase();
      if (RATIO_4K.indexOf(upper) >= 0) {
        if (resolution !== "4K") throw new Error(upper + " ratio requires resolution 4K");
        if (hasFrames) throw new Error(upper + " ratio is not supported for image-to-video");
        ratio = upper;
      } else {
        throw new Error("ratio must be one of adaptive, " + RATIOS.join(", ") + ", UHD, DCI");
      }
    }
  }
  if ((taskType === "edit" || taskType === "extend") && ratio !== RATIO_ADAPTIVE) {
    throw new Error(taskType + " tasks require ratio adaptive");
  }
  return ratio;
}

function hasExplicitDuration(request, metadata) {
  const candidates = [metadata.duration, request.duration, request.seconds];
  for (const raw of candidates) {
    if (raw === undefined || raw === null || trimmed(raw) === "") continue;
    return true;
  }
  return false;
}

// 时长取值与计费口径一致：metadata > 顶层 duration > seconds > 缺省 5 秒。
// 视频编辑要求 duration=-1（智能时长），由插件内部下发；其余任务越界在预扣费
// 之前拒绝，避免上游异步失败后走退款。
function outboundDuration(request, metadata, taskType) {
  if (taskType === "edit") {
    if (hasExplicitDuration(request, metadata)) {
      throw new Error("edit tasks use automatic duration; omit duration");
    }
    return AUTO_DURATION;
  }
  const candidates = [metadata.duration, request.duration, request.seconds];
  for (const raw of candidates) {
    if (raw === undefined || raw === null || trimmed(raw) === "") continue;
    const seconds = Number(raw);
    if (!Number.isInteger(seconds) || seconds < MIN_DURATION || seconds > MAX_DURATION) {
      throw new Error(
        "duration must be an integer between " + MIN_DURATION + " and " + MAX_DURATION + " seconds",
      );
    }
    return seconds;
  }
  return DEFAULT_DURATION;
}

// 请求归一结果：submit 请求体与 submit 期计费 facts 都从这一份推导，避免两处
// 口径分叉。
function plan(request, model) {
  const prompt = trimmed(request.prompt);
  if (!prompt) throw new Error("prompt is required");
  const metadata = asObject(request.metadata) || {};
  const taskType = outboundTaskType(metadata);
  const media = buildMedia(request, metadata);
  validateMedia(media, taskType);
  const hasFrames = media.some(function (item) {
    return FRAME_MEDIA_TYPES.indexOf(item.type) >= 0;
  });
  const resolution = outboundResolution(request, metadata, model);
  const dynamicRange = outboundDynamicRange(metadata, resolution);
  return {
    prompt: prompt,
    taskType: taskType,
    media: media,
    resolution: resolution,
    dynamicRange: dynamicRange,
    sendDynamicRange: resolution === "4K" || metadata.dynamic_range !== undefined,
    ratio: outboundRatio(request, metadata, taskType, hasFrames, resolution),
    duration: outboundDuration(request, metadata, taskType),
    audio: optionalBoolean(metadata, "audio"),
    returnLastFrame: optionalBoolean(metadata, "return_last_frame"),
    watermark: optionalBoolean(metadata, "watermark"),
    outputFormat: outboundFormat(metadata, resolution),
    action: media.length === 0
      ? "text_to_video"
      : hasFrames
        ? "image_to_video"
        : "reference_to_video",
  };
}

function estimatedSeconds(duration) {
  return duration > 0 ? duration : DEFAULT_DURATION;
}

export function buildSubmitRequest(ctx) {
  const request = ctx.requestBody || {};
  const model = trimmed(ctx.upstreamModel) || trimmed(request.model);
  if (!model) throw new Error("model is required");
  const planned = plan(request, model);
  const input = { prompt: planned.prompt };
  if (planned.media.length) input.media = planned.media;
  const parameters = {
    reference_task_type: planned.taskType,
    resolution: planned.resolution,
    ratio: planned.ratio,
    duration: planned.duration,
  };
  if (planned.sendDynamicRange) parameters.dynamic_range = planned.dynamicRange;
  if (planned.audio !== undefined) parameters.audio = planned.audio;
  if (planned.returnLastFrame !== undefined) parameters.return_last_frame = planned.returnLastFrame;
  if (planned.outputFormat) parameters.output_format = planned.outputFormat;
  if (planned.watermark !== undefined) parameters.watermark = planned.watermark;
  return {
    url: ctx.baseUrl + SUBMIT_PATH,
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Accept: "application/json",
      Authorization: "Bearer " + ctx.apiKey,
      "X-DashScope-Async": "enable",
    },
    body: { model: model, input: input, parameters: parameters },
    action: planned.action,
  };
}

export function parseSubmitResponse(ctx, resp) {
  const body = asObject(resp && resp.body);
  if (!body) throw new Error("unexpected submit response");
  const output = asObject(body.output) || {};
  const taskId = trimmed(output.task_id);
  if (taskId) return { taskId: taskId, taskData: body };
  const code = trimmed(body.code) || trimmed(output.code);
  const message = trimmed(body.message) || trimmed(output.message);
  const detail = [code, message].filter(function (part) {
    return part !== "";
  });
  throw new Error(detail.length ? detail.join(": ") : "submit response has no task id");
}

export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl + TASKS_PATH + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: { Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
  };
}

// 查询响应可能是上游直出 {output:{...}}，也可能是平台包装 {code, data:{output}}。
function taskOutput(value) {
  const body = asObject(value) || {};
  const inner = asObject(body.data) || body;
  return asObject(inner.output) || inner;
}

export function parseTaskResult(ctx, body) {
  const envelope = asObject(body) || {};
  const output = taskOutput(envelope);
  const status = trimmed(output.task_status).toUpperCase();
  if (status === "PENDING") return { status: "QUEUED" };
  if (status === "RUNNING") return { status: "IN_PROGRESS" };
  if (status === "SUCCEEDED") {
    const url = trimmed(output.video_url);
    if (!url) return { status: "FAILURE", reason: "task succeeded without a video url" };
    return { status: "SUCCESS", url: url };
  }
  if (status === "FAILED" || status === "CANCELED" || status === "UNKNOWN") {
    // UNKNOWN = task_id 不存在或已过 24 小时有效期，按失败终态收敛，避免无限轮询
    const code = trimmed(output.code) || trimmed(envelope.code);
    const message = trimmed(envelope.message) || trimmed(output.message);
    let reason = message || code;
    if (code && message && message !== code) reason = code + ": " + message;
    if (status === "UNKNOWN" && !reason) reason = "task not found or expired";
    return { status: "FAILURE", reason: reason || "task failed" };
  }
  return { status: "UNKNOWN", reason: "unrecognized task status: " + trimmed(output.task_status) };
}

export function extractUsage(ctx) {
  // 计费走模型级 tiered_expr（网关按插件 usage facts 求值），不提供 billing_ratios 系数
  if (ctx.usagePurpose === "billing_ratios") return null;
  const request = ctx.requestBody || {};
  const model = trimmed(ctx.upstreamModel) || trimmed(request.model);
  const planned = plan(request, model);
  const seconds = estimatedSeconds(planned.duration);
  return {
    seconds: seconds,
    input_seconds: 0,
    output_seconds: seconds,
    resolution_tier: planned.resolution,
    dynamic_range: planned.dynamicRange,
  };
}

function usageNumber(value) {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) return null;
  return value;
}

function resolutionFromSR(value) {
  const sr = usageNumber(value);
  if (sr === 480) return "480P";
  if (sr === 720) return "720P";
  if (sr === 1080) return "1080P";
  if (sr === 2160) return "4K";
  return "";
}

// 完成态 facts：上游 usage.duration 是计费总秒数（输入+输出），
// input_video_duration / output_video_duration 拆分输入与输出秒数（prime 两者
// 单价不同）；SR 是实际输出档位。缺失字段不写 0——保留提交阶段估算值，负值视为
// 未上报。
export function extractUsageOnComplete(task, taskResult, body) {
  const envelope = asObject(body) || {};
  const inner = asObject(envelope.data) || envelope;
  const usage = asObject(inner.usage) || {};
  const facts = {};
  const total = usageNumber(usage.duration);
  if (total !== null && total > 0) facts.seconds = Math.min(total, 3600);
  const input = usageNumber(usage.input_video_duration);
  const output = usageNumber(usage.output_video_duration);
  const inputKnown = input !== null;
  let outputSeconds = output !== null ? output : 0;
  let outputKnown = output !== null;
  if (!outputKnown && total !== null && total > 0 && total >= (input || 0)) {
    outputSeconds = total - (input || 0);
    outputKnown = true;
  }
  if (inputKnown) facts.input_seconds = Math.min(input, 3600);
  if (outputKnown) facts.output_seconds = Math.min(outputSeconds, 3600);
  const tier = resolutionFromSR(usage.SR);
  if (tier) facts.resolution_tier = tier;
  const dynamicRange = trimmed(usage.dynamic_range).toLowerCase();
  if (dynamicRange === "sdr" || dynamicRange === "hdr") facts.dynamic_range = dynamicRange;
  return facts;
}

export function listArtifacts(task) {
  if (!task || task.status !== "SUCCESS") return [];
  const output = taskOutput(task.data);
  return trimmed(output.video_url) ? [{ key: "video", type: "video" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  const url = trimmed(taskOutput(ctx.data).video_url);
  if (!url) throw new Error("artifact_not_found");
  // 结果地址是 OSS 临时签名 URL（鉴权在查询串里），不带渠道凭证直接回源
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
}
