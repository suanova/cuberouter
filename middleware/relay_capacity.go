package middleware

import (
	"net/http"

	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/gin-gonic/gin"
)

// RelayCapacity 统计进入 relay 子组的请求：进入时在途并发 +1，请求结束（含下游
// 任一中止，defer 保证执行）时 -1 并给当前容量桶记一次尝试（attempts）。
// 在全部 8 个挂载点中它都是本组链上最先执行的计数中间件——紧接 RouteTag/
// pinRoute 之后、先于 TokenAuth/UserAuth 与 SystemPerformanceCheck——保证口径
// 统一（spec §3.2「含未过鉴权/被拒」）：进入子组的请求无论其后被鉴权拒绝、被
// 过载保护以 503 拒绝、还是被限流拒绝，都已计入 attempts，且处理期间（含被拒
// 前的检查/等待时段）在途 gauge 覆盖。被过载保护 503 拒绝的请求另由
// SystemPerformanceCheck 的 503 分支调用 RecordOverloadReject 计入
// rejected_503（见 performance.go），即 attempts ⊇ rejected_503。
//
// 同时它是错误指标的单一记录出口：controller.Relay 或显式出口写入的归因优先；
// 中间件直接 abort 的请求按 context error code / HTTP 状态兜底；panic 记为
// gateway/internal 后原样 re-panic，交给外层 gin Recovery 写 500。
func RelayCapacity() gin.HandlerFunc {
	return func(c *gin.Context) {
		perfmetrics.RelayRequestStart()
		defer func() {
			if recovered := recover(); recovered != nil {
				attr := errattribution.Attribution{
					Source: errattribution.SourceGateway, Category: "internal", Code: "panic",
				}
				perfmetrics.RecordRelayOutcome(perfmetrics.ErrorOutcome{
					ModelName:   c.GetString("original_model"),
					ChannelId:   int64(c.GetInt("channel_id")),
					Attribution: &attr,
				})
				perfmetrics.RelayRequestEnd()
				panic(recovered)
			}
			recordRelayErrorOutcome(c)
			perfmetrics.RelayRequestEnd()
		}()
		c.Next()
	}
}

func recordRelayErrorOutcome(c *gin.Context) {
	attr, ok := requestErrorAttribution(c)
	if !ok && c.Writer.Status() >= http.StatusBadRequest {
		attr = errattribution.Classify(errattribution.Input{
			ErrorCode:  requestErrorCode(c),
			StatusCode: c.Writer.Status(),
		})
		ok = true
	}
	var attribution *errattribution.Attribution
	if ok {
		attribution = &attr
	}
	perfmetrics.RecordRelayOutcome(perfmetrics.ErrorOutcome{
		ModelName:   c.GetString("original_model"),
		ChannelId:   int64(c.GetInt("channel_id")),
		Attribution: attribution,
	})
}
