package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// Keep only one bounded, ephemeral set of overflow rows. The small persistent
// report remains readable by older workers. A restart requires a fresh check.
var taskPages struct {
	sync.RWMutex
	batch string
	rows  []json.RawMessage
}

type taskReportHeader struct {
	FollowVersion int               `json:"follow_version"`
	Batch         string            `json:"batch"`
	Total         int               `json:"total"`
	CheckedAt     int64             `json:"checked_at"`
	Config        string            `json:"config_revision"`
	Stale         bool              `json:"stale"`
	Rows          []json.RawMessage `json:"rows"`
}

func taskHeader(raw string) taskReportHeader {
	var report struct {
		Tasks taskReportHeader `json:"task_pricing"`
	}
	if common.UnmarshalJsonStr(raw, &report) != nil {
		return taskReportHeader{}
	}
	return report.Tasks
}

func storeTaskReport(value string, details json.RawMessage) error {
	report := taskHeader(value)
	var rows []json.RawMessage
	if len(details) > 0 && (len(details) > 8<<20 || len(report.Batch) != 16 ||
		common.Unmarshal(details, &rows) != nil || len(rows) != report.Total || len(rows) > 50000) {
		return errors.New("INVALID_TASK_SNAPSHOT")
	}
	taskPages.Lock()
	defer taskPages.Unlock()
	if err := model.UpdateOptionsBulk(map[string]string{operation_setting.UpstreamPriceSyncReportOptionKey: value}); err != nil {
		return err
	}
	if len(rows) > 0 || report.Batch != taskPages.batch {
		taskPages.batch, taskPages.rows = report.Batch, rows
	}
	return nil
}

func currentTaskReport() taskReportHeader {
	taskPages.RLock()
	defer taskPages.RUnlock()
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[operation_setting.UpstreamPriceSyncReportOptionKey]
	common.OptionMapRWMutex.RUnlock()
	report := taskHeader(raw)
	if report.Batch != "" && report.Batch == taskPages.batch && len(report.Rows) < report.Total && len(taskPages.rows) == report.Total {
		report.Rows = taskPages.rows
	}
	return report
}

func (r taskReportHeader) matches(batch string, checkedAt int64) bool {
	return checkedAt == r.CheckedAt && r.approvalIssue(batch, checkedAt) == ""
}

// A manual review may span a scheduled check. The worker fingerprints the
// entire report and configuration independently of its timestamp. Require
// both timestamps to be fresh and never accept an older server snapshot.
// Automatic grants still require an exact timestamp via matches.
func (r taskReportHeader) approvalIssue(batch string, checkedAt int64) string {
	now := time.Now().Unix()
	switch {
	case r.Stale || r.Total <= 0 || len(r.Rows) != r.Total || len(r.Batch) != 16 ||
		checkedAt < now-3600 || checkedAt > r.CheckedAt || r.CheckedAt > now+60:
		return "TASK_REPORT_EXPIRED"
	case r.Config == "" || r.Config != taskSettingsRevision():
		return "TASK_CONFIG_CHANGED"
	case batch != r.Batch:
		return "TASK_REPORT_CHANGED"
	}
	return ""
}

func ListTaskPriceRows(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if _, ok := requireBrowserSession(c); !ok {
		return
	}
	offset, err := strconv.Atoi(c.Query("offset"))
	report := currentTaskReport()
	if err != nil || offset < 0 || offset >= len(report.Rows) || report.Batch == "" || report.Batch != c.Query("batch") || len(report.Rows) != report.Total {
		taskFailure(c, http.StatusConflict, "TASK_SNAPSHOT_UNAVAILABLE")
		return
	}
	common.ApiSuccess(c, gin.H{"batch": report.Batch, "total": report.Total, "rows": report.Rows[offset:min(offset+100, len(report.Rows))]})
}
