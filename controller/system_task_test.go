package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMidjourneyPollingLateSuccessAndChannelIsolation(t *testing.T) {
	previous, previousLog := model.DB, model.LOG_DB
	cache, batch := common.MemoryCacheEnabled, common.BatchUpdateEnabled
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previous, previousLog
		common.MemoryCacheEnabled, common.BatchUpdateEnabled = cache, batch
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Midjourney{}))
	common.MemoryCacheEnabled, common.BatchUpdateEnabled = false, false
	service.InitHttpClient()
	when := time.Now().Add(-65 * time.Minute).UnixMilli()
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "example", Quota: 10000, UsedQuota: 3000, Status: 1}).Error)
	for index, status := range []string{"SUCCESS", "IN_PROGRESS", "FAILURE"} {
		id := index + 1
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `[{"id":"shared","submitTime":%d,"status":"%s","progress":"50%%","imageUrl":"https://example.invalid/%d.png"}]`, when, status, id)
		}))
		t.Cleanup(srv.Close)
		base := srv.URL
		require.NoError(t, db.Create(&model.Channel{Id: id, Name: status, Type: 2, Group: "default", Status: 1, Key: "example", BaseURL: &base, UsedQuota: 1000}).Error)
		require.NoError(t, db.Create(&model.Midjourney{UserId: 1, ChannelId: id, MjId: "shared", SubmitTime: when, Progress: "50%", Status: "IN_PROGRESS", Quota: 1000}).Error)
	}
	summary := runMidjourneyTaskUpdateOnce(t.Context(), nil)
	require.Equal(t, 3, summary.UnfinishedTasks)
	assert.Zero(t, runMidjourneyTaskUpdateOnce(t.Context(), nil).UnfinishedTasks)
	var got []model.Midjourney
	require.NoError(t, db.Order("channel_id").Find(&got).Error)
	require.Len(t, got, 3)
	assert.Equal(t, "SUCCESS", got[0].Status)
	assert.Equal(t, "100%", got[0].Progress)
	assert.Equal(t, "https://example.invalid/1.png", got[0].ImageUrl)
	assert.Equal(t, 1000, got[0].Quota)
	for _, task := range got[1:] {
		assert.Equal(t, "FAILURE", task.Status)
		assert.Zero(t, task.Quota)
	}
	var user model.User
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 12000, user.Quota)
	assert.Equal(t, 1000, user.UsedQuota)
}

func TestSystemTaskListFiltersAndPaginationResponse(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	require.NoError(t, db.Create(&[]model.SystemTask{
		{TaskID: "older", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusFailed},
		{TaskID: "newer", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusFailed},
		{TaskID: "other-status", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusSucceeded},
		{TaskID: "other-type", Type: model.SystemTaskTypeChannelTest, Status: model.SystemTaskStatusFailed},
	}).Error)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/system-task/list?scope=history&type=model_update&status=failed&offset=1&limit=1", nil)
	ListSystemTasks(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool                       `json:"success"`
		Total   int64                      `json:"total"`
		Data    []model.SystemTaskResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.EqualValues(t, 2, response.Total)
	require.Len(t, response.Data, 1)
	assert.Equal(t, "older", response.Data[0].TaskID)
}

func TestSystemTaskInvalidFiltersAreRejected(t *testing.T) {
	for _, tc := range []struct {
		query   string
		handler gin.HandlerFunc
	}{
		{"?scope=invalid", ListSystemTasks},
		{"?status=unknown", ListSystemTasks},
		{"?offset=-1", ListSystemTasks},
		{"?limit=invalid", ListSystemTasks},
		{"?status=unknown", DeleteSystemTaskHistory},
		{"?scope=invalid", DeleteSystemTaskHistory},
	} {
		t.Run(tc.query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/"+tc.query, nil)
			tc.handler(c)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.JSONEq(t, `{"success":false,"message":"invalid system task filters"}`, recorder.Body.String())
		})
	}
}
