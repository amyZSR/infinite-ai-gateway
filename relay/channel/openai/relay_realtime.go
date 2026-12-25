package openai

import (
	"fmt"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func OpenaiRealtimeHandler(c *gin.Context, info *relaycommon.RelayInfo) (*types.NewAPIError, *dto.RealtimeUsage) {
	if info == nil || info.ClientWs == nil || info.TargetWs == nil {
		return types.NewError(fmt.Errorf("invalid websocket connection"), types.ErrorCodeBadResponse), nil
	}

	info.IsStream = true
	clientConn := info.ClientWs
	targetConn := info.TargetWs

	errChan := make(chan error, 2)
	sumUsage := &dto.RealtimeUsage{}
	localUsage := &dto.RealtimeUsage{}

	var clientWriteMu, targetWriteMu sync.Mutex
	writeClient := func(message []byte) error {
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		return helper.WssString(c, clientConn, string(message))
	}
	writeTarget := func(message []byte) error {
		targetWriteMu.Lock()
		defer targetWriteMu.Unlock()
		return helper.WssString(c, targetConn, string(message))
	}
	plugins := requestplugin.NewRealtime(c, info, func(message []byte) {
		if err := writeClient(message); err != nil {
			select {
			case errChan <- fmt.Errorf("error writing to client: %v", err):
			default:
			}
		}
	}, func(message []byte) {
		if err := writeTarget(message); err != nil {
			select {
			case errChan <- fmt.Errorf("error writing to target: %v", err):
			default:
			}
		}
	})
	if plugins != nil {
		// The consume log reads what the plugins did once the session ends.
		defer plugins.Close(info)
	}

	// Only the session loop mutates usage and reservations. Readers may
	// unblock after disconnect, but cannot charge an already settled session.
	type frame struct {
		client  bool
		message []byte
		err     error
	}
	frames := make(chan frame)
	stopped := make(chan struct{})
	defer close(stopped)
	read := func(conn *websocket.Conn, client bool) {
		defer func() {
			if r := recover(); r != nil {
				select {
				case errChan <- fmt.Errorf("panic in websocket reader: %v", r):
				case <-stopped:
				}
			}
		}()
		for {
			_, message, err := conn.ReadMessage()
			select {
			case frames <- frame{client: client, message: message, err: err}:
			case <-stopped:
				return
			}
			if err != nil {
				return
			}
		}
	}
	gopool.Go(func() { read(clientConn, true) })
	gopool.Go(func() { read(targetConn, false) })

	handle := func(f frame) error {
		message := f.message
		realtimeEvent := &dto.RealtimeEvent{}
		if err := common.Unmarshal(message, realtimeEvent); err != nil {
			return fmt.Errorf("error unmarshalling message: %w", err)
		}
		var err error
		if f.client {
			if plugins != nil {
				patched, dropped := plugins.ClientEvent(realtimeEvent.Type, message)
				if dropped {
					return nil
				}
				if patched != nil {
					message, realtimeEvent = patched, &dto.RealtimeEvent{}
					if err = common.Unmarshal(message, realtimeEvent); err != nil {
						return fmt.Errorf("error unmarshalling message: %v", err)
					}
				}
			}

			if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdate {
				if realtimeEvent.Session != nil {
					if realtimeEvent.Session.Tools != nil {
						info.RealtimeTools = realtimeEvent.Session.Tools
					}
				}
			}

			textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
			if err != nil {
				return fmt.Errorf("error counting text token: %v", err)
			}
			logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
			localUsage.TotalTokens += textToken + audioToken
			localUsage.InputTokens += textToken + audioToken
			localUsage.InputTokenDetails.TextTokens += textToken
			localUsage.InputTokenDetails.AudioTokens += audioToken

			err = writeTarget(message)
			if err != nil {
				return fmt.Errorf("error writing to target: %v", err)
			}
			return nil
		}

		info.SetFirstResponseTime()
		quota := 0
		if realtimeEvent.Type == dto.RealtimeEventTypeResponseDone {
			if realtimeEvent.Response == nil {
				return fmt.Errorf("realtime response.done missing response")
			}
			usage := realtimeEvent.Response.Usage
			if usage == nil {
				text, audio, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
				if err != nil {
					return err
				}
				info.IsFirstRequest = false
				localUsage.TotalTokens += text + audio
				localUsage.InputTokens += text + audio
				localUsage.InputTokenDetails.TextTokens += text
				localUsage.InputTokenDetails.AudioTokens += audio
				usage = localUsage
			}
			// An explicit usage replaces this round's estimate, even when
			// zero. Clear it before reserving so a failure cannot replay it.
			localUsage = &dto.RealtimeUsage{}
			if err := addRealtimeUsage(sumUsage, usage); err != nil {
				return err
			}
			quota, err = service.PreWssConsumeQuota(c, info, usage)
			if err != nil {
				return fmt.Errorf("error reserving realtime usage: %w", err)
			}
		} else if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdated || realtimeEvent.Type == dto.RealtimeEventTypeSessionCreated {
			realtimeSession := realtimeEvent.Session
			if realtimeSession != nil {
				// update audio format
				info.InputAudioFormat = common.GetStringIfEmpty(realtimeSession.InputAudioFormat, info.InputAudioFormat)
				info.OutputAudioFormat = common.GetStringIfEmpty(realtimeSession.OutputAudioFormat, info.OutputAudioFormat)
			}
		} else {
			textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
			if err != nil {
				return fmt.Errorf("error counting text token: %v", err)
			}
			logger.LogInfo(c, common.LogText("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
			localUsage.TotalTokens += textToken + audioToken
			localUsage.OutputTokens += textToken + audioToken
			localUsage.OutputTokenDetails.TextTokens += textToken
			localUsage.OutputTokenDetails.AudioTokens += audioToken
		}

		if plugins != nil {
			var responseUsage *dto.RealtimeUsage
			if realtimeEvent.Response != nil {
				responseUsage = realtimeEvent.Response.Usage
			}
			plugins.ServerEvent(realtimeEvent.Type, message, responseUsage, quota)
		} else if err = writeClient(message); err != nil {
			return fmt.Errorf("error writing to client: %v", err)
		}
		return nil
	}

session:
	for {
		select {
		case f := <-frames:
			if f.err != nil {
				if !websocket.IsCloseError(f.err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					logger.LogError(c, common.LogText("realtime error: %s", f.err.Error()))
				}
				break session
			}
			if err := handle(f); err != nil {
				logger.LogError(c, common.LogText("realtime error: %s", err.Error()))
				break session
			}
		case err := <-errChan:
			logger.LogError(c, common.LogText("realtime error: %s", err.Error()))
			break session
		case <-c.Request.Context().Done():
			break session
		}
	}

	// Only an unfinished round needs the local estimate at disconnect.
	if err := addRealtimeUsage(sumUsage, localUsage); err != nil {
		logger.LogError(c, common.LogText("realtime error: %s", err.Error()))
	}
	return nil, sumUsage
}

func addRealtimeUsage(totalUsage, usage *dto.RealtimeUsage) error {
	if usage.TotalTokens == 0 {
		return nil
	}
	// Reject invalid upstream counts before changing any accumulated field.
	if usage.TotalTokens < 0 || usage.TotalTokens > common.MaxQuota-totalUsage.TotalTokens ||
		usage.InputTokens < 0 || usage.InputTokens > common.MaxQuota-totalUsage.InputTokens ||
		usage.OutputTokens < 0 || usage.OutputTokens > common.MaxQuota-totalUsage.OutputTokens ||
		usage.InputTokenDetails.CachedTokens < 0 || usage.InputTokenDetails.CachedTokens > common.MaxQuota-totalUsage.InputTokenDetails.CachedTokens ||
		usage.InputTokenDetails.TextTokens < 0 || usage.InputTokenDetails.TextTokens > common.MaxQuota-totalUsage.InputTokenDetails.TextTokens ||
		usage.InputTokenDetails.AudioTokens < 0 || usage.InputTokenDetails.AudioTokens > common.MaxQuota-totalUsage.InputTokenDetails.AudioTokens ||
		usage.OutputTokenDetails.TextTokens < 0 || usage.OutputTokenDetails.TextTokens > common.MaxQuota-totalUsage.OutputTokenDetails.TextTokens ||
		usage.OutputTokenDetails.AudioTokens < 0 || usage.OutputTokenDetails.AudioTokens > common.MaxQuota-totalUsage.OutputTokenDetails.AudioTokens {
		return fmt.Errorf("invalid realtime token counts")
	}
	totalUsage.TotalTokens += usage.TotalTokens
	totalUsage.InputTokens += usage.InputTokens
	totalUsage.OutputTokens += usage.OutputTokens
	totalUsage.InputTokenDetails.CachedTokens += usage.InputTokenDetails.CachedTokens
	totalUsage.InputTokenDetails.TextTokens += usage.InputTokenDetails.TextTokens
	totalUsage.InputTokenDetails.AudioTokens += usage.InputTokenDetails.AudioTokens
	totalUsage.OutputTokenDetails.TextTokens += usage.OutputTokenDetails.TextTokens
	totalUsage.OutputTokenDetails.AudioTokens += usage.OutputTokenDetails.AudioTokens
	return nil
}
