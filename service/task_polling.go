package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
)

// TaskPollingAdaptor 定义轮询所需的最小适配器接口，避免 service -> relay 的循环依赖
type TaskPollingAdaptor interface {
	Init(info *relaycommon.RelayInfo)
	FetchTask(baseURL string, key string, task *model.Task, proxy string) (*http.Response, error)
	ParseTaskResult(task *model.Task, resp *http.Response, body []byte) (*relaycommon.TaskInfo, error)
	// AdjustBillingOnComplete 在任务到达终态（成功/失败）时由轮询循环调用。
	// 返回正数触发差额结算（补扣/退还），返回 0 保持预扣费金额不变。
	AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int
}

type BatchTaskPollingAdaptor interface {
	TaskPollingAdaptor
	FetchMode() string
	FetchBatchTasks(baseURL, key string, tasks []*model.Task, proxy string) (*http.Response, error)
	ParseBatchResult(tasks []*model.Task, resp *http.Response, body []byte) (map[string]*BatchTaskResult, error)
}

type BatchTaskResult struct {
	TaskInfo   relaycommon.TaskInfo
	Action     string
	SubmitTime int64
	StartTime  int64
	FinishTime int64
	Data       any
}

// GetTaskAdaptorFunc 由 main 包注入，用于获取指定平台的任务适配器。
// 打破 service -> relay -> relay/channel -> service 的循环依赖。
var GetTaskAdaptorFunc func(platform constant.TaskPlatform) TaskPollingAdaptor

// sweepTimedOutTasks 在主轮询之前独立清理超时任务。
// 每次最多处理 100 条，剩余的下个周期继续处理。
// 使用 per-task CAS (UpdateWithStatus) 防止覆盖被正常轮询已推进的任务。
func sweepTimedOutTasks(ctx context.Context) {
	if constant.TaskTimeoutMinutes <= 0 {
		return
	}
	cutoff := time.Now().Unix() - int64(constant.TaskTimeoutMinutes)*60
	tasks := model.GetTimedOutUnfinishedTasks(cutoff, 100)
	if len(tasks) == 0 {
		return
	}

	reason := fmt.Sprintf("任务超时（%d分钟）", constant.TaskTimeoutMinutes)
	legacyReason := "任务超时（旧系统遗留任务，不进行退款，请联系管理员）"
	timedOutCount := failAndRefundTasks(ctx, tasks, reason, legacyReason)

	if timedOutCount > 0 {
		logger.LogInfo(ctx, fmt.Sprintf("sweepTimedOutTasks: timed out %d tasks", timedOutCount))
	}
}

// failAndRefundTasks 把一批任务逐条终态化为 FAILURE，并按退款策略处理预扣额度：
// 旧系统遗留任务（SubmitTime 早于 TaskRefundLegacyCutoff）不退款，只清掉 quota；
// 其余任务通过 RefundTaskQuota 全额退款。返回成功推进终态的任务数。
//
// 逐条走 UpdateWithStatus 状态 CAS，避免无守卫的批量更新覆盖被正常轮询推进的状态；
// 失败的退款恰好由赢得 CAS 的那一次调用执行，保证预扣额度至多结算一次。
func failAndRefundTasks(ctx context.Context, tasks []*model.Task, reason string, legacyReason string) int {
	now := time.Now().Unix()
	transitionedCount := 0

	for _, task := range tasks {
		isLegacy := task.SubmitTime > 0 && task.SubmitTime < model.TaskRefundLegacyCutoff

		oldStatus := task.Status
		task.Status = model.TaskStatusFailure
		task.Progress = taskcommon.ProgressComplete
		task.FinishTime = now
		if isLegacy {
			task.FailReason = legacyReason
			// 旧系统任务明确不退款，随终态 CAS 一并清掉 quota，
			// 避免留下可再次退款的计费状态。
			task.Quota = 0
		} else {
			task.FailReason = reason
			prepareTaskSettlementSnapshot(task, nil, relaycommon.FailTaskInfo(reason))
		}

		won, err := task.UpdateWithStatus(oldStatus)
		if err != nil {
			logger.LogError(ctx, fmt.Sprintf("failAndRefundTasks CAS update error for task id=%d: %v", task.ID, err))
			continue
		}
		if !won {
			logger.LogInfo(ctx, fmt.Sprintf("failAndRefundTasks: task id=%d already transitioned, skip", task.ID))
			continue
		}
		transitionedCount++
		if !isLegacy && task.Quota != 0 {
			if !settleTaskFromSnapshot(ctx, task) {
				RefundTaskQuota(ctx, task, reason)
			}
		}
	}

	return transitionedCount
}

// TaskPollSummary is the result recorded on an async_task_poll system task row,
// summarizing one polling pass.
type TaskPollSummary struct {
	// UnfinishedTasks counts the tasks selected for this pass. TaskQueryLimit
	// caps each platform independently, so the total can exceed that value.
	UnfinishedTasks  int `json:"unfinished_tasks"`
	PlatformsScanned int `json:"platforms_scanned"`
	NullTasksFailed  int `json:"null_tasks_failed"`
}

// RunTaskPollingOnce performs one async-task (Suno/video) polling pass
// synchronously. It honors ctx cancellation (the system-task runner cancels it
// when the lease is lost) and, when report is non-nil, reports progress as
// (processedPlatforms, totalPlatforms). It returns immediately if the task
// adaptor factory has not been wired yet, to avoid a nil call during startup.
func RunTaskPollingOnce(ctx context.Context, report func(processed, total int)) TaskPollSummary {
	summary := TaskPollSummary{}
	if GetTaskAdaptorFunc == nil {
		return summary
	}
	if ctx == nil {
		ctx = context.Background()
	}

	common.SysLog("任务进度轮询开始")
	sweepTimedOutTasks(ctx)
	platforms, err := model.GetUnFinishSyncTaskPlatforms()
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("async task polling: list unfinished platforms failed: %v", err))
		common.SysLog("任务进度轮询完成")
		return summary
	}
	platformTask := make(map[constant.TaskPlatform][]*model.Task, len(platforms))
	for _, platform := range platforms {
		tasks, err := model.GetUnFinishSyncTasksByPlatform(platform, constant.TaskQueryLimit)
		if err != nil {
			logger.LogError(ctx, fmt.Sprintf("async task polling: query platform %q failed: %v", platform, err))
			continue
		}
		if len(tasks) == 0 {
			continue
		}
		platformTask[platform] = tasks
		summary.UnfinishedTasks += len(tasks)
	}

	totalPlatforms := len(platformTask)
	summary.PlatformsScanned = totalPlatforms
	var (
		wg        sync.WaitGroup
		reportMu  sync.Mutex
		summaryMu sync.Mutex
		processed int
	)
	reportStart := func() {
		if report == nil {
			return
		}
		reportMu.Lock()
		defer reportMu.Unlock()
		report(processed, totalPlatforms)
	}
	reportDone := func() {
		if report == nil {
			return
		}
		reportMu.Lock()
		defer reportMu.Unlock()
		processed++
		report(processed, totalPlatforms)
	}
	reportStart()
	for platform, tasks := range platformTask {
		if ctx.Err() != nil {
			break
		}
		platform, tasks := platform, tasks
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			taskChannelM := make(map[int][]string)
			taskM := make(map[string]*model.Task)
			nullUpstreamTasks := make([]*model.Task, 0)
			for _, task := range tasks {
				upstreamID := task.GetUpstreamTaskID()
				if upstreamID == "" {
					// 没有上游任务 ID 的任务永远无法轮询，只能按失败终结；
					// 交给 failAndRefundTasks 补上 fail_reason/finish_time 并退款。
					nullUpstreamTasks = append(nullUpstreamTasks, task)
					continue
				}
				taskM[upstreamID] = task
				taskChannelM[task.ChannelId] = append(taskChannelM[task.ChannelId], upstreamID)
			}
			if len(nullUpstreamTasks) > 0 {
				summaryMu.Lock()
				summary.NullTasksFailed += len(nullUpstreamTasks)
				summaryMu.Unlock()
				reason := "任务缺少上游任务ID，无法继续查询任务状态，请联系管理员"
				legacyReason := "任务缺少上游任务ID（旧系统遗留任务，不进行退款，请联系管理员）"
				failedCount := failAndRefundTasks(ctx, nullUpstreamTasks, reason, legacyReason)
				logger.LogInfo(ctx, fmt.Sprintf("Fix null task_id task: failed %d of %d", failedCount, len(nullUpstreamTasks)))
			}
			if len(taskChannelM) > 0 {
				DispatchPlatformUpdate(ctx, platform, taskChannelM, taskM)
			}
			reportDone()
		}()
	}
	wg.Wait()
	if report != nil && ctx.Err() == nil {
		reportMu.Lock()
		report(totalPlatforms, totalPlatforms)
		reportMu.Unlock()
	}
	common.SysLog("任务进度轮询完成")
	return summary
}

// DispatchPlatformUpdate 按平台分发轮询更新
func DispatchPlatformUpdate(ctx context.Context, platform constant.TaskPlatform, taskChannelM map[int][]string, taskM map[string]*model.Task) {
	if ctx == nil {
		ctx = context.Background()
	}
	if platform == constant.TaskPlatformMidjourney {
		// MJ 轮询由其自身处理，这里预留入口
		return
	}
	adaptor := GetTaskAdaptorFunc(platform)
	if batchAdaptor, ok := adaptor.(BatchTaskPollingAdaptor); ok && batchAdaptor.FetchMode() == "batch" {
		if err := UpdateBatchTasks(ctx, batchAdaptor, taskChannelM, taskM); err != nil {
			common.SysLog(fmt.Sprintf("UpdateBatchTasks fail: %s", err))
		}
		return
	}
	if err := UpdateVideoTasks(ctx, platform, taskChannelM, taskM); err != nil {
		common.SysLog(fmt.Sprintf("UpdateVideoTasks fail: %s", err))
	}
}

func UpdateBatchTasks(ctx context.Context, adaptor BatchTaskPollingAdaptor, taskChannelM map[int][]string, taskM map[string]*model.Task) error {
	for channelId, taskIds := range taskChannelM {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := updateBatchTasks(ctx, adaptor, channelId, taskIds, taskM)
		if err != nil {
			logger.LogError(ctx, fmt.Sprintf("渠道 #%d 更新异步任务失败: %s", channelId, err.Error()))
		}
	}
	return nil
}

func updateBatchTasks(ctx context.Context, adaptor BatchTaskPollingAdaptor, channelId int, taskIds []string, taskM map[string]*model.Task) error {
	logger.LogInfo(ctx, fmt.Sprintf("渠道 #%d 未完成的任务有: %d", channelId, len(taskIds)))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(taskIds) == 0 {
		return nil
	}
	ch, err := model.CacheGetChannel(channelId)
	if err != nil {
		// 渠道信息读取失败既可能是瞬态抖动（DB/缓存），也可能是渠道确实被移除。
		// 一律按瞬态失败计入轮询失败预算：预算内任务保持存活（渠道恢复后继续轮询），
		// 预算耗尽后由 failTaskFromPoll 统一失败并退款，一次抖动不会静默判死整批任务。
		channelTasks := make([]*model.Task, 0, len(taskIds))
		for _, upstreamID := range taskIds {
			if task := taskM[upstreamID]; task != nil {
				channelTasks = append(channelTasks, task)
			}
		}
		detail := fmt.Sprintf("channel %d: %s", channelId, err.Error())
		if recordErr := recordPollFailureForTasks(ctx, adaptor, channelTasks, pollClassChannelLookup, 0, detail); recordErr != nil {
			common.SysLog(fmt.Sprintf("UpdateSunoTask error: %v", recordErr))
		}
		return fmt.Errorf("CacheGetChannel failed: %w", err)
	}
	proxy := ch.GetSetting().Proxy
	baseURL := ch.GetBaseURL()
	if baseURL == "" {
		baseURL = constant.GetChannelBaseURL(ch.Type)
	}
	tasks := make([]*model.Task, 0, len(taskIds))
	for _, upstreamID := range taskIds {
		if task := taskM[upstreamID]; task != nil {
			tasks = append(tasks, task)
		}
	}
	if len(tasks) == 0 {
		return nil
	}
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelBaseUrl: baseURL}
	info.ApiKey = ch.Key
	adaptor.Init(info)
	resp, err := adaptor.FetchBatchTasks(baseURL, ch.Key, tasks, proxy)
	if err != nil {
		common.SysLog(fmt.Sprintf("Get Task Do req error: %v", err))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransport, 0, err.Error())
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		common.SysLog(fmt.Sprintf("Get Suno Task parse body error: %v", err))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransport, resp.StatusCode, err.Error())
	}
	switch classifyPollHTTP(resp.StatusCode) {
	case pollClassNotFound:
		return failTasksFromPoll(ctx, adaptor, tasks, fmt.Sprintf("upstream task not found (HTTP %d)", resp.StatusCode))
	case pollClassAuth:
		logger.LogWarn(ctx, fmt.Sprintf("task poll auth failure channel_id=%d http=%d", channelId, resp.StatusCode))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassAuth, resp.StatusCode, "")
	case pollClassTransient:
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransient, resp.StatusCode, "")
	}
	responseItems, err := adaptor.ParseBatchResult(tasks, resp, responseBody)
	if err != nil {
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassHookError, resp.StatusCode, err.Error())
	}
	for upstreamID, responseItem := range responseItems {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		task := taskM[upstreamID]
		if task == nil {
			logger.LogWarn(ctx, fmt.Sprintf("Batch task response ignored: unknown task_id=%s", upstreamID))
			continue
		}
		snap := task.Snapshot()
		parsedStatus := model.TaskStatus(responseItem.TaskInfo.Status)
		if parsedStatus == model.TaskStatusUnknown || parsedStatus == "" || !knownPollStatus(parsedStatus) {
			if err := recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, responseItem.TaskInfo.Reason); err != nil {
				common.SysLog("UpdateSunoTask task error: " + err.Error())
			}
			continue
		}
		if classifyPollHTTP(resp.StatusCode) == pollClassOtherClient && isNonTerminalPollStatus(parsedStatus) {
			if err := recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, responseItem.TaskInfo.Reason); err != nil {
				common.SysLog("UpdateSunoTask task error: " + err.Error())
			}
			continue
		}
		if isNonTerminalPollStatus(parsedStatus) {
			task.PrivateData.PollFailures = 0
		}
		if len(responseItem.TaskInfo.PluginState) > 0 {
			task.PrivateData.PluginState = responseItem.TaskInfo.PluginState
		}
		task.Status = lo.If(parsedStatus != "", parsedStatus).Else(task.Status)
		task.FailReason = lo.If(responseItem.TaskInfo.Reason != "", responseItem.TaskInfo.Reason).Else(task.FailReason)
		task.SubmitTime = lo.If(responseItem.SubmitTime != 0, responseItem.SubmitTime).Else(task.SubmitTime)
		task.StartTime = lo.If(responseItem.StartTime != 0, responseItem.StartTime).Else(task.StartTime)
		task.FinishTime = lo.If(responseItem.FinishTime != 0, responseItem.FinishTime).Else(task.FinishTime)
		if responseItem.TaskInfo.Progress != "" {
			task.Progress = responseItem.TaskInfo.Progress
		}
		if responseItem.TaskInfo.Reason != "" || task.Status == model.TaskStatusFailure {
			logger.LogInfo(ctx, task.TaskID+" 构建失败，"+task.FailReason)
			task.Status = model.TaskStatusFailure
			task.Progress = "100%"
		}
		if responseItem.TaskInfo.Status == model.TaskStatusSuccess {
			task.Progress = "100%"
		}
		if responseItem.Data != nil {
			task.SetData(responseItem.Data)
		} else if task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure {
			logger.LogWarn(ctx, fmt.Sprintf(
				"Batch task %s reached terminal status without data; preserving existing task data",
				task.TaskID,
			))
		}
		if responseItem.TaskInfo.Url != "" {
			task.PrivateData.ResultURL = responseItem.TaskInfo.Url
		}

		isDone := task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure
		terminalTransition := isDone && snap.Status != task.Status
		if terminalTransition && task.Status == model.TaskStatusFailure {
			prepareTaskSettlementSnapshot(task, adaptor, &responseItem.TaskInfo)
		}
		won, updateErr := task.UpdateWithStatus(snap.Status)
		if updateErr != nil {
			common.SysLog("UpdateSunoTask task error: " + updateErr.Error())
			continue
		}
		if !won {
			logger.LogWarn(ctx, fmt.Sprintf("Batch task %s already transitioned by another process, skip billing", task.TaskID))
			continue
		}
		if terminalTransition {
			var billingSettled bool
			if task.Status == model.TaskStatusFailure {
				billingSettled = settleTaskFromSnapshot(ctx, task)
			} else {
				billingSettled = settleTaskBillingOnComplete(ctx, adaptor, task, &responseItem.TaskInfo)
			}
			if task.Status == model.TaskStatusFailure && !billingSettled && task.Quota != 0 {
				RefundTaskQuota(ctx, task, task.FailReason)
			}
		} else {
			// 任务还在跑，把组织账本会话的租约往后推：轮询可能持续几十分钟，
			// 租约一过修复协程就会把这笔在途预扣当成崩溃残留退掉。
			if err := TouchTaskBillingSession(task); err != nil {
				logger.LogWarn(ctx, fmt.Sprintf("fail to touch task billing session %s: %s", task.TaskID, err.Error()))
			}
		}
	}
	return nil
}

// UpdateVideoTasks 按渠道更新所有视频任务
func UpdateVideoTasks(ctx context.Context, platform constant.TaskPlatform, taskChannelM map[int][]string, taskM map[string]*model.Task) error {
	channelIDs := make([]int, 0, len(taskChannelM))
	for channelID := range taskChannelM {
		channelIDs = append(channelIDs, channelID)
	}
	sort.Ints(channelIDs)

	var wg sync.WaitGroup
	for _, channelId := range channelIDs {
		taskIds := taskChannelM[channelId]
		if len(taskIds) == 0 {
			continue
		}
		taskIds = append([]string(nil), taskIds...)

		wg.Add(1)
		gopool.Go(func() {
			defer wg.Done()
			if err := updateVideoTasks(ctx, platform, channelId, taskIds, taskM); err != nil {
				logger.LogError(ctx, fmt.Sprintf("Channel #%d failed to update video async tasks: %s", channelId, err.Error()))
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func updateVideoTasks(ctx context.Context, platform constant.TaskPlatform, channelId int, taskIds []string, taskM map[string]*model.Task) error {
	logger.LogInfo(ctx, fmt.Sprintf("Channel #%d pending video tasks: %d", channelId, len(taskIds)))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(taskIds) == 0 {
		return nil
	}
	adaptor := GetTaskAdaptorFunc(platform)
	if adaptor == nil {
		return fmt.Errorf("video adaptor not found")
	}
	cacheGetChannel, err := model.CacheGetChannel(channelId)
	if err != nil {
		// 渠道信息读取失败既可能是瞬态抖动（DB/缓存），也可能是渠道确实被移除。
		// 一律按瞬态失败计入轮询失败预算：预算内任务保持存活（渠道恢复后继续轮询），
		// 预算耗尽后由 failTaskFromPoll 统一失败并退款，一次抖动不会静默判死整批任务。
		channelTasks := make([]*model.Task, 0, len(taskIds))
		for _, upstreamID := range taskIds {
			if task := taskM[upstreamID]; task != nil {
				channelTasks = append(channelTasks, task)
			}
		}
		detail := fmt.Sprintf("channel %d: %s", channelId, err.Error())
		if recordErr := recordPollFailureForTasks(ctx, adaptor, channelTasks, pollClassChannelLookup, 0, detail); recordErr != nil {
			common.SysLog(fmt.Sprintf("UpdateVideoTask error: %v", recordErr))
		}
		return fmt.Errorf("CacheGetChannel failed: %w", err)
	}
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelBaseUrl: cacheGetChannel.GetBaseURL(),
	}
	info.ApiKey = cacheGetChannel.Key
	adaptor.Init(info)
	disablePollingSleep := cacheGetChannel.GetOtherSettings().DisableTaskPollingSleep
	for i, taskId := range taskIds {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := updateVideoSingleTask(ctx, adaptor, cacheGetChannel, taskId, taskM); err != nil {
			logger.LogError(ctx, fmt.Sprintf("Failed to update video task %s: %s", taskId, err.Error()))
		}
		if disablePollingSleep || i == len(taskIds)-1 {
			continue
		}

		// sleep 1 second between tasks for this channel only.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	return nil
}

func updateVideoSingleTask(ctx context.Context, adaptor TaskPollingAdaptor, ch *model.Channel, taskId string, taskM map[string]*model.Task) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	baseURL := constant.GetChannelBaseURL(ch.Type)
	if ch.GetBaseURL() != "" {
		baseURL = ch.GetBaseURL()
	}
	proxy := ch.GetSetting().Proxy

	task := taskM[taskId]
	if task == nil {
		logger.LogError(ctx, fmt.Sprintf("Task %s not found in taskM", taskId))
		return fmt.Errorf("task %s not found", taskId)
	}
	key := ch.Key

	privateData := task.PrivateData
	if privateData.Key != "" {
		key = privateData.Key
	}
	snap := task.Snapshot()
	resp, err := adaptor.FetchTask(baseURL, key, task, proxy)
	if err != nil {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransport, 0, err.Error())
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransport, resp.StatusCode, err.Error())
	}

	logger.LogDebug(ctx, "updateVideoSingleTask response: %s", responseBody)

	switch classifyPollHTTP(resp.StatusCode) {
	case pollClassNotFound:
		return failTaskFromPoll(ctx, adaptor, task, snap.Status, fmt.Sprintf("upstream task not found (HTTP %d)", resp.StatusCode))
	case pollClassAuth:
		logger.LogWarn(ctx, fmt.Sprintf("task poll auth failure channel_id=%d task=%s http=%d", ch.Id, task.TaskID, resp.StatusCode))
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassAuth, resp.StatusCode, "")
	case pollClassTransient:
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransient, resp.StatusCode, "")
	}

	taskResult := &relaycommon.TaskInfo{}
	// try parse as CubeRouter response format
	// 按 DTO 解析而不是 model.Task：model.Task 的 PrivateData 是 json:"-"，
	// 从上游信封里解不出 result_url，成功任务会被写成自指的代理地址
	// {ServerAddress}/v1/videos/{id}/content，客户端拿到的链接直接不可用。
	var responseItems taskdto.TaskResponse[taskdto.TaskDto]
	if err = common.Unmarshal(responseBody, &responseItems); err == nil && responseItems.IsSuccess() {
		logger.LogDebug(ctx, "updateVideoSingleTask parsed as CubeRouter response format: %+v", responseItems)
		t := responseItems.Data
		taskResult.TaskID = t.TaskID
		taskResult.Status = t.Status
		taskResult.Url = t.ResultURL
		taskResult.Progress = t.Progress
		taskResult.Reason = t.FailReason
		task.Data = t.Data
	} else if taskResult, err = adaptor.ParseTaskResult(task, resp, responseBody); err != nil {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassHookError, resp.StatusCode, err.Error())
	}

	logger.LogDebug(ctx, "updateVideoSingleTask taskResult: %+v", taskResult)

	parsedStatus := model.TaskStatus(taskResult.Status)
	if parsedStatus == model.TaskStatusUnknown || parsedStatus == "" || !knownPollStatus(parsedStatus) {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail(taskResult.Reason, responseBody))
	}
	if classifyPollHTTP(resp.StatusCode) == pollClassOtherClient && isNonTerminalPollStatus(parsedStatus) {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail(taskResult.Reason, responseBody))
	}

	task.Data = redactVideoResponseBody(responseBody)
	if len(taskResult.PluginState) > 0 {
		task.PrivateData.PluginState = taskResult.PluginState
	}
	if isNonTerminalPollStatus(parsedStatus) {
		task.PrivateData.PollFailures = 0
	}

	now := time.Now().Unix()
	shouldFinalizeBilling := false

	task.Status = parsedStatus
	switch parsedStatus {
	case model.TaskStatusSubmitted:
		task.Progress = taskcommon.ProgressSubmitted
	case model.TaskStatusQueued:
		task.Progress = taskcommon.ProgressQueued
	case model.TaskStatusInProgress:
		task.Progress = taskcommon.ProgressInProgress
		if task.StartTime == 0 {
			task.StartTime = now
		}
	case model.TaskStatusSuccess:
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = now
		}
		if strings.HasPrefix(taskResult.Url, "data:") {
			// data: URI (e.g. Vertex base64 encoded video) — keep in Data, not in ResultURL
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		} else if taskResult.Url != "" {
			// Direct upstream URL (e.g. Kling, Ali, Doubao, etc.)
			task.PrivateData.ResultURL = taskResult.Url
		} else {
			// No URL from adaptor — construct proxy URL using public task ID
			task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
		}
		shouldFinalizeBilling = true
	case model.TaskStatusFailure:
		logger.LogJson(ctx, fmt.Sprintf("Task %s failed", taskId), task)
		task.Status = model.TaskStatusFailure
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = now
		}
		task.FailReason = taskResult.Reason
		logger.LogInfo(ctx, fmt.Sprintf("Task %s failed: %s", task.TaskID, task.FailReason))
		taskResult.Progress = taskcommon.ProgressComplete
		shouldFinalizeBilling = true
	}
	if taskResult.Progress != "" {
		task.Progress = taskResult.Progress
	}

	isDone := task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure
	terminalTransition := isDone && snap.Status != task.Status
	if terminalTransition && task.Status == model.TaskStatusFailure {
		prepareTaskSettlementSnapshot(task, adaptor, taskResult)
	}
	if terminalTransition {
		won, err := task.UpdateWithStatus(snap.Status)
		if err != nil {
			logger.LogError(ctx, fmt.Sprintf("UpdateWithStatus failed for task %s: %s", task.TaskID, err.Error()))
			shouldFinalizeBilling = false
		} else if !won {
			logger.LogWarn(ctx, fmt.Sprintf("Task %s CAS lost or no-op update, skip billing", task.TaskID))
			shouldFinalizeBilling = false
		}
	} else if !snap.Equal(task.Snapshot()) {
		if _, err := task.UpdateWithStatus(snap.Status); err != nil {
			logger.LogError(ctx, fmt.Sprintf("Failed to update task %s: %s", task.TaskID, err.Error()))
		}
	} else {
		// No changes, skip update
		logger.LogDebug(ctx, "No update needed for task %s", task.TaskID)
	}

	if shouldFinalizeBilling {
		var billingSettled bool
		if task.Status == model.TaskStatusFailure && task.PrivateData.PendingSettlement != nil {
			billingSettled = settleTaskFromSnapshot(ctx, task)
		} else {
			billingSettled = settleTaskBillingOnComplete(ctx, adaptor, task, taskResult)
		}
		if task.Status == model.TaskStatusFailure && !billingSettled && task.Quota != 0 {
			RefundTaskQuota(ctx, task, task.FailReason)
		}
	} else {
		// 任务还在跑，把组织账本会话的租约往后推，避免修复协程误退在途预扣。
		if err := TouchTaskBillingSession(task); err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("fail to touch task billing session %s: %s", task.TaskID, err.Error()))
		}
	}

	return nil
}

func redactVideoResponseBody(body []byte) []byte {
	var m map[string]any
	if err := common.Unmarshal(body, &m); err != nil {
		return body
	}
	resp, _ := m["response"].(map[string]any)
	if resp != nil {
		delete(resp, "bytesBase64Encoded")
		if v, ok := resp["video"].(string); ok {
			resp["video"] = truncateBase64(v)
		}
		if vs, ok := resp["videos"].([]any); ok {
			for i := range vs {
				if vm, ok := vs[i].(map[string]any); ok {
					delete(vm, "bytesBase64Encoded")
				}
			}
		}
	}
	b, err := common.Marshal(m)
	if err != nil {
		return body
	}
	return b
}

func truncateBase64(s string) string {
	const maxKeep = 256
	if len(s) <= maxKeep {
		return s
	}
	return s[:maxKeep] + "..."
}

// autoDurationAdjustedQuota 把自动时长任务的预扣额度按上游实际秒数折算。
// 预扣额 = 基础价 × 各倍率（含 seconds 快照），按秒表的计费额度与 seconds
// 线性；上游实际秒数来自完成事实 UsageFacts["seconds"]。快照缺失、事实
// 非法（≤0、超上限、非数值）或与快照相等时返回 false，保留预扣——宁可
// 不动也不能拿不可信的值当乘数。
// a1 任务（或带已持久化精确值）用提交时精确值乘实际秒数比例后单次 round
// 决定钱包额度；仅有快照可重建的 legacy 任务保持旧的整数折算（钱包不因
// 升级改变），重建的 a1 精确值只用于日志对账并标 legacy；快照不足以重建
// 时省略 exact。
func autoDurationAdjustedQuota(bc *model.TaskBillingContext, task *model.Task, taskResult *relaycommon.TaskInfo) (TaskQuotaCharge, *common.QuotaClamp, bool) {
	if bc == nil || taskResult == nil {
		return TaskQuotaCharge{}, nil, false
	}
	preSeconds, ok := bc.OtherRatios["seconds"]
	if !ok || math.IsNaN(preSeconds) || math.IsInf(preSeconds, 0) || preSeconds <= 0 {
		return TaskQuotaCharge{}, nil, false
	}
	raw, ok := taskResult.UsageFacts["seconds"]
	if !ok {
		return TaskQuotaCharge{}, nil, false
	}
	var actualSeconds float64
	switch value := raw.(type) {
	case float64:
		actualSeconds = value
	case int:
		actualSeconds = float64(value)
	case int64:
		actualSeconds = float64(value)
	default:
		return TaskQuotaCharge{}, nil, false
	}
	if math.IsNaN(actualSeconds) || math.IsInf(actualSeconds, 0) ||
		actualSeconds <= 0 || actualSeconds > float64(relaycommon.MaxTaskDurationSeconds) {
		return TaskQuotaCharge{}, nil, false
	}
	if actualSeconds == preSeconds {
		return TaskQuotaCharge{}, nil, false
	}
	if preExact, ok := taskBillingPrechargeExact(task); ok {
		numerator := preExact.Mul(decimal.NewFromFloat(actualSeconds))
		denominator := decimal.NewFromFloat(preSeconds)
		// Keep the persisted exact metadata above the 12-place log format and
		// away from Div's 16-place boundary before the integer conversion.
		exact := numerator.DivRound(denominator, 30)
		_, hasStoredExact := taskBillingStoredExact(task)
		if taskBillingRuleVersion(task) == common.BillingRuleVersionA1 || hasStoredExact {
			// 钱包额度直接从分子/分母做一次 half-away-from-zero，避免 Div
			// 先按固定小数位舍入再取整导致边界多收 1 quota。
			quota, clamp := common.QuotaFromDecimalRatioChecked(numerator, denominator)
			return TaskQuotaCharge{Quota: quota, Exact: exact}, clamp, true
		}
		// 旧任务没有权威精确快照：钱包差额仍按旧整数折算，重建的 a1 精确值
		// 仅作为日志对账元数据，避免升级改变在途任务的实际扣费。
		quota, clamp := common.QuotaRoundChecked(float64(task.Quota) * actualSeconds / preSeconds)
		return TaskQuotaCharge{Quota: quota, Exact: exact}, clamp, true
	}
	quota, clamp := common.QuotaRoundChecked(float64(task.Quota) * actualSeconds / preSeconds)
	return TaskQuotaCharge{Quota: quota, ExactUnavailable: true}, clamp, true
}

type completionSnapshotAdaptor struct {
	quota int
}

func (completionSnapshotAdaptor) Init(*relaycommon.RelayInfo) {}

func (completionSnapshotAdaptor) FetchTask(string, string, *model.Task, string) (*http.Response, error) {
	return nil, nil
}

func (completionSnapshotAdaptor) ParseTaskResult(*model.Task, *http.Response, []byte) (*relaycommon.TaskInfo, error) {
	return nil, nil
}

func (a completionSnapshotAdaptor) AdjustBillingOnComplete(*model.Task, *relaycommon.TaskInfo) int {
	return a.quota
}

func pendingFailureSettlePlan(charge TaskQuotaCharge, reason string, clamp *common.QuotaClamp) *model.TaskPendingSettlementPlan {
	exactUsable := taskQuotaChargeExactUsable(charge, []*common.QuotaClamp{clamp})
	plan := &model.TaskPendingSettlementPlan{
		Settle:           true,
		Quota:            charge.Quota,
		ExactUnavailable: !exactUsable,
		Reason:           reason,
	}
	if exactUsable {
		plan.ExactQuota = common.FormatExactQuotaState(charge.Exact)
	}
	if clamp != nil {
		plan.Clamp = &model.TaskPendingSettlementClamp{
			Op:       clamp.Op,
			Kind:     clamp.Kind,
			Original: strconv.FormatFloat(clamp.Original, 'g', -1, 64),
			Clamped:  clamp.Clamped,
		}
	}
	return plan
}

// planPendingFailureSettlement freezes the failure billing decision before the
// terminal CAS. Recovery replays this plan instead of re-reading live pricing.
func planPendingFailureSettlement(task *model.Task, taskResult *relaycommon.TaskInfo, adjustedQuota int) *model.TaskPendingSettlementPlan {
	refundOnly := &model.TaskPendingSettlementPlan{}
	if task == nil {
		return refundOnly
	}
	if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
		return refundOnly
	}
	if bc := task.PrivateData.BillingContext; bc != nil && bc.PerCallBilling {
		if bc.AutoDuration && !IsOrganizationBilling(TaskBillingRelayInfo(task)) {
			if charge, clamp, ok := autoDurationAdjustedQuota(bc, task, taskResult); ok {
				return pendingFailureSettlePlan(charge, "自动时长按实际时长结算", clamp)
			}
		}
		return refundOnly
	}
	if adjustedQuota > 0 {
		return pendingFailureSettlePlan(TaskQuotaCharge{Quota: adjustedQuota, ExactUnavailable: true}, "adaptor计费调整", nil)
	}
	tokens := 0
	if taskResult != nil {
		tokens = taskResult.TotalTokens
		if tokens == 0 && taskResult.CompletionTokens > 0 {
			tokens = taskResult.CompletionTokens
		}
	}
	if tokens > 0 {
		if charge, reason, clamp, ok := planTaskQuotaByTokens(task, tokens); ok {
			return pendingFailureSettlePlan(charge, reason, clamp)
		}
	}
	return refundOnly
}

func pendingFailurePlanCharge(plan *model.TaskPendingSettlementPlan) (TaskQuotaCharge, *common.QuotaClamp) {
	charge := TaskQuotaCharge{Quota: plan.Quota, ExactUnavailable: plan.ExactUnavailable}
	if !plan.ExactUnavailable {
		exact, err := decimal.NewFromString(plan.ExactQuota)
		if err == nil && !exact.IsNegative() {
			charge.Exact = exact
		} else {
			charge.ExactUnavailable = true
		}
	}
	var clamp *common.QuotaClamp
	if plan.Clamp != nil {
		original, err := strconv.ParseFloat(plan.Clamp.Original, 64)
		if err != nil {
			original = 0
		}
		clamp = &common.QuotaClamp{
			Op:       plan.Clamp.Op,
			Kind:     plan.Clamp.Kind,
			Original: original,
			Clamped:  plan.Clamp.Clamped,
		}
	}
	return charge, clamp
}

func prepareTaskSettlementSnapshot(task *model.Task, adaptor TaskPollingAdaptor, taskResult *relaycommon.TaskInfo) {
	if task == nil || task.Status != model.TaskStatusFailure {
		return
	}
	snapshot := &model.TaskPendingSettlement{}
	if taskResult != nil {
		bc := task.PrivateData.BillingContext
		needsAdaptorAdjust := bc == nil || (bc.TieredSnapshot == nil && !bc.PerCallBilling)
		if adaptor != nil && needsAdaptorAdjust {
			snapshot.AdjustedQuota = adaptor.AdjustBillingOnComplete(task, taskResult)
		}
		snapshot.TotalTokens = taskResult.TotalTokens
		snapshot.CompletionTokens = taskResult.CompletionTokens
		if len(taskResult.UsageFacts) > 0 {
			facts := make(map[string]any, len(taskResult.UsageFacts))
			for key, value := range taskResult.UsageFacts {
				facts[key] = value
			}
			snapshot.UsageFacts = facts
		}
	}
	snapshot.Plan = planPendingFailureSettlement(task, taskResult, snapshot.AdjustedQuota)
	task.PrivateData.PendingSettlement = snapshot
}

func settleTaskFromSnapshot(ctx context.Context, task *model.Task) bool {
	handled, _ := settleTaskFromSnapshotResult(ctx, task)
	return handled
}

func settleTaskFromSnapshotResult(ctx context.Context, task *model.Task) (bool, bool) {
	if task == nil {
		return true, true
	}
	adaptor := completionSnapshotAdaptor{}
	taskResult := relaycommon.FailTaskInfo(task.FailReason)
	if snapshot := task.PrivateData.PendingSettlement; snapshot != nil {
		adaptor.quota = snapshot.AdjustedQuota
		taskResult = &relaycommon.TaskInfo{
			Status:           string(model.TaskStatusFailure),
			TotalTokens:      snapshot.TotalTokens,
			CompletionTokens: snapshot.CompletionTokens,
			UsageFacts:       snapshot.UsageFacts,
		}
	}
	return settleTaskBillingOnCompleteResult(ctx, adaptor, task, taskResult)
}

func executePendingFailureUsageSettlementResult(ctx context.Context, task *model.Task, charge TaskQuotaCharge, reason string, clamps ...*common.QuotaClamp) (bool, bool) {
	claimed, err := task.ClaimSettlementOwnership()
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("任务 %s 占用结算所有权失败: %s", task.TaskID, err.Error()))
		return true, false
	}
	if !claimed {
		stillPending, lookupErr := task.SettlementStillPending()
		if lookupErr != nil {
			logger.LogError(ctx, fmt.Sprintf("任务 %s 查询结算状态失败: %s", task.TaskID, lookupErr.Error()))
			return true, false
		}
		if stillPending {
			logger.LogInfo(ctx, fmt.Sprintf("任务 %s 已由其他结算/退款流程接管，跳过结算", task.TaskID))
			return true, false
		}
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 结算已由其他流程完成，跳过结算", task.TaskID))
		return true, true
	}
	claimTimestamp := task.SettlementClaimedAt
	settled, retryable := RecalculateTaskQuota(ctx, task, charge, reason, clamps...)
	if !settled && retryable {
		// The failed transaction rolled back the persisted markers; restore the
		// in-memory ownership handle before releasing only our own lease.
		task.SettlementPending = true
		task.SettlementClaimedAt = claimTimestamp
		if releaseErr := task.ReleaseSettlementClaim(); releaseErr != nil {
			logger.LogWarn(ctx, fmt.Sprintf("释放任务结算占用失败 task %s: %s", task.TaskID, releaseErr.Error()))
		}
	}
	return true, settled
}

func authorizePendingFailureRefundResult(ctx context.Context, task *model.Task) (bool, bool) {
	authorized, err := task.AuthorizeRefundFromSettlement()
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("任务 %s 授权退款失败: %s", task.TaskID, err.Error()))
		return true, false
	}
	if !authorized {
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 已由其他结算/退款流程接管，跳过退款", task.TaskID))
		return true, true
	}
	return false, true
}

func settlePendingFailureTaskResult(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, taskResult *relaycommon.TaskInfo) (bool, bool) {
	if snapshot := task.PrivateData.PendingSettlement; snapshot != nil && snapshot.Plan != nil {
		plan := snapshot.Plan
		if !plan.Settle {
			return authorizePendingFailureRefundResult(ctx, task)
		}
		charge, clamp := pendingFailurePlanCharge(plan)
		if clamp != nil {
			logger.LogWarn(ctx, fmt.Sprintf("任务 %s 结算额度发生饱和: %+v", task.TaskID, clamp))
			return executePendingFailureUsageSettlementResult(ctx, task, charge, plan.Reason, clamp)
		}
		return executePendingFailureUsageSettlementResult(ctx, task, charge, plan.Reason)
	}
	if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
		return authorizePendingFailureRefundResult(ctx, task)
	}
	if bc := task.PrivateData.BillingContext; bc != nil && bc.PerCallBilling {
		if bc.AutoDuration && !IsOrganizationBilling(TaskBillingRelayInfo(task)) {
			if charge, clamp, ok := autoDurationAdjustedQuota(bc, task, taskResult); ok {
				if clamp != nil {
					logger.LogWarn(ctx, fmt.Sprintf("任务 %s 自动时长结算额度发生饱和: %+v", task.TaskID, clamp))
				}
				return executePendingFailureUsageSettlementResult(ctx, task, charge, "自动时长按实际时长结算", clamp)
			}
		}
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 按次计费，跳过差额结算", task.TaskID))
		return authorizePendingFailureRefundResult(ctx, task)
	}
	if adaptor != nil && taskResult != nil {
		if actualQuota := adaptor.AdjustBillingOnComplete(task, taskResult); actualQuota > 0 {
			return executePendingFailureUsageSettlementResult(ctx, task, TaskQuotaCharge{Quota: actualQuota, ExactUnavailable: true}, "adaptor计费调整")
		}
	}
	tokens := 0
	if taskResult != nil {
		tokens = taskResult.TotalTokens
		if tokens == 0 && taskResult.CompletionTokens > 0 {
			tokens = taskResult.CompletionTokens
		}
	}
	if tokens > 0 {
		if charge, reason, clamp, ok := planTaskQuotaByTokens(task, tokens); ok {
			return executePendingFailureUsageSettlementResult(ctx, task, charge, reason, clamp)
		}
	}
	return authorizePendingFailureRefundResult(ctx, task)
}

// settleTaskBillingOnComplete 任务完成时的统一计费调整。
// 返回 true 表示用量结算路径已接管最终计费；失败任务仅在返回 false 时补做全额退款。
// 优先级：1. tiered snapshot → 2. adaptor 调整 → 3. token 重算。
//
// 表达式求值失败会保留预扣额度，因此也视为已接管，避免错误全退。
func settleTaskBillingOnComplete(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, taskResult *relaycommon.TaskInfo) bool {
	handled, _ := settleTaskBillingOnCompleteResult(ctx, adaptor, task, taskResult)
	return handled
}

func settleTaskBillingOnCompleteResult(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, taskResult *relaycommon.TaskInfo) (bool, bool) {
	if task.Status == model.TaskStatusFailure && task.SettlementPending {
		return settlePendingFailureTaskResult(ctx, adaptor, task, taskResult)
	}
	if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
		// 用量表达式结算只适用于成功任务；失败任务由调用方全额退款。
		if task.Status == model.TaskStatusFailure {
			return false, true
		}
		usageFacts := make(map[string]any, len(bc.TieredSnapshot.UsageFacts)+len(taskResult.UsageFacts))
		for key, value := range bc.TieredSnapshot.UsageFacts {
			usageFacts[key] = value
		}
		for key, value := range taskResult.UsageFacts {
			usageFacts[key] = value
		}
		result, err := billingexpr.ComputeTieredQuotaWithRequest(bc.TieredSnapshot, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: usageFacts})
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("任务 %s 表达式结算失败，保留预扣额度: %v", task.TaskID, err))
			return true, true
		}
		if result.Clamp != nil {
			logger.LogWarn(ctx, fmt.Sprintf("任务 %s 表达式结算额度发生饱和: %+v", task.TaskID, result.Clamp))
		}
		bc.TieredSnapshot.UsageFacts = usageFacts
		bc.TieredSnapshot.EstimatedTier = result.MatchedTier
		settled, _ := RecalculateTaskQuota(ctx, task, TaskQuotaCharge{Quota: result.ActualQuotaAfterGroup, Exact: result.ActualQuotaAfterGroupExact}, "任务用量表达式结算", result.Clamp)
		return true, settled
	}
	// 按次计费的成功任务保持预扣；失败任务由调用方全额退款。
	if bc := task.PrivateData.BillingContext; bc != nil && bc.PerCallBilling {
		// 自动时长（duration:-1）任务提交时只能按兜底秒数预扣，上游实际
		// 时长只有完成响应才知道：按实际秒数等比例折算差额。其余按次任务
		// 保持预扣（固定价格不因上游回显改变）。
		// 组织计费除外：组织账本会话在提交时已按预扣额结算（BillingSession
		// .Settle），完成阶段再按不同金额结算会撞 organization idempotency
		// conflict——该约束同样存在于 tiered 表达式结算。这里保持组织任务
		// 预扣（与改动前一致），不引入新的报错噪音。
		if bc.AutoDuration && !IsOrganizationBilling(TaskBillingRelayInfo(task)) {
			if charge, clamp, ok := autoDurationAdjustedQuota(bc, task, taskResult); ok {
				// 饱和必须可审计：即使差额为 0（RecalculateTaskQuota 会提前
				// 返回、不落 log 标记），也要发一条与请求关联的告警。
				if clamp != nil {
					logger.LogWarn(ctx, fmt.Sprintf("任务 %s 自动时长结算额度发生饱和: %+v", task.TaskID, clamp))
				}
				settled, _ := RecalculateTaskQuota(ctx, task, charge, "自动时长按实际时长结算", clamp)
				return true, settled
			}
		}
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 按次计费，跳过差额结算", task.TaskID))
		return false, true
	}
	// 优先让 adaptor 决定最终额度。
	if actualQuota := adaptor.AdjustBillingOnComplete(task, taskResult); actualQuota > 0 {
		// Adaptor 契约只返回整数 quota，不能还原取整前精确值；按未知 exact
		// 结算，避免日志与任务状态伪造精确金额。
		settled, _ := RecalculateTaskQuota(ctx, task, TaskQuotaCharge{Quota: actualQuota, ExactUnavailable: true}, "adaptor计费调整")
		return true, settled
	}
	// 回退到 token 重算。
	tokens := taskResult.TotalTokens
	if tokens == 0 && taskResult.CompletionTokens > 0 {
		tokens = taskResult.CompletionTokens
	}
	if tokens > 0 {
		settled := RecalculateTaskQuotaByTokens(ctx, task, tokens)
		return settled, settled
	}
	return false, true
}

const (
	pollClassOK            = "ok"
	pollClassOtherClient   = "other_client"
	pollClassNotFound      = "not_found"
	pollClassAuth          = "auth"
	pollClassTransient     = "transient"
	pollClassUnrecognized  = "unrecognized"
	pollClassHookError     = "hook_error"
	pollClassTransport     = "transport_error"
	pollClassChannelLookup = "channel_lookup"
)

func classifyPollHTTP(statusCode int) string {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return pollClassOK
	case statusCode == http.StatusNotFound || statusCode == http.StatusGone:
		return pollClassNotFound
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return pollClassAuth
	case statusCode == http.StatusTooManyRequests || statusCode >= 500:
		return pollClassTransient
	case statusCode >= 400 && statusCode < 500:
		return pollClassOtherClient
	default:
		return pollClassTransient
	}
}

func knownPollStatus(status model.TaskStatus) bool {
	switch status {
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress, model.TaskStatusSuccess, model.TaskStatusFailure:
		return true
	default:
		return false
	}
}

func isNonTerminalPollStatus(status model.TaskStatus) bool {
	switch status {
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress:
		return true
	default:
		return false
	}
}

func pollFailureReason(class string, statusCode int, detail string) string {
	reason := fmt.Sprintf("poll failed: %s", class)
	if statusCode > 0 {
		reason = fmt.Sprintf("poll failed: %s (HTTP %d)", class, statusCode)
	}
	if detail != "" {
		reason = reason + ": " + detail
	}
	return reason
}

// unrecognizedPollDetail pairs the plugin's reason with a bounded copy of the
// upstream body so the WARN line is enough to diagnose a parser gap.
func unrecognizedPollDetail(reason string, body []byte) string {
	const maxBodyChars = 512
	redacted := string(redactVideoResponseBody(body))
	if len(redacted) > maxBodyChars {
		redacted = redacted[:maxBodyChars] + "…"
	}
	if strings.TrimSpace(reason) == "" {
		return "body=" + redacted
	}
	return reason + "; body=" + redacted
}

func recordPollFailure(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, fromStatus model.TaskStatus, class string, statusCode int, detail string) error {
	task.PrivateData.PollFailures++
	if class == pollClassUnrecognized || class == pollClassHookError {
		// The redacted body is intentionally not persisted to Task.Data on these
		// paths, so the WARN line is the only operator-visible copy of what the
		// plugin could not interpret.
		logger.LogWarn(ctx, fmt.Sprintf("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, class, task.PrivateData.PollFailures, statusCode, detail))
	}
	// TASK_POLL_MAX_FAILURES <= 0 disables the consecutive-failure cutoff, matching
	// TASK_TIMEOUT_MINUTES semantics; the 24h sweep remains the only backstop.
	if constant.TaskPollMaxFailures > 0 && task.PrivateData.PollFailures >= constant.TaskPollMaxFailures {
		return failTaskFromPoll(ctx, adaptor, task, fromStatus, pollFailureReason(class, statusCode, detail))
	}
	if _, err := task.UpdateWithStatus(fromStatus); err != nil {
		return err
	}
	return nil
}

func recordPollFailureForTasks(ctx context.Context, adaptor TaskPollingAdaptor, tasks []*model.Task, class string, statusCode int, detail string) error {
	var firstErr error
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := recordPollFailure(ctx, adaptor, task, task.Status, class, statusCode, detail); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func failTaskFromPoll(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, fromStatus model.TaskStatus, reason string) error {
	now := time.Now().Unix()
	task.Status = model.TaskStatusFailure
	task.Progress = taskcommon.ProgressComplete
	if task.FinishTime == 0 {
		task.FinishTime = now
	}
	task.FailReason = reason
	taskResult := relaycommon.FailTaskInfo(reason)
	prepareTaskSettlementSnapshot(task, adaptor, taskResult)
	won, err := task.UpdateWithStatus(fromStatus)
	if err != nil {
		return err
	}
	if !won {
		return nil
	}
	billingSettled := settleTaskFromSnapshot(ctx, task)
	if !billingSettled && task.Quota != 0 {
		RefundTaskQuota(ctx, task, reason)
	}
	return nil
}

func failTasksFromPoll(ctx context.Context, adaptor TaskPollingAdaptor, tasks []*model.Task, reason string) error {
	var firstErr error
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := failTaskFromPoll(ctx, adaptor, task, task.Status, reason); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
