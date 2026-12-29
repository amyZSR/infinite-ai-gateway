package model

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestPriceSyncCommandDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			oldType := common.MainDatabaseType()
			previous := common.OptionMap
			common.OptionMap = map[string]string{}
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				common.SetMainDatabaseType(oldType)
				initCol()
				common.OptionMap = previous
				require.NoError(t, db.Migrator().DropTable(&Option{}))
			})
			require.NoError(t, db.AutoMigrate(&Option{}))
			const key = operation_setting.UpstreamPriceSyncCommandOptionKey
			const report = operation_setting.UpstreamPriceSyncReportOptionKey
			read := func() string {
				t.Helper()
				var row Option
				require.NoError(t, db.Where(&Option{Key: key}).First(&row).Error)
				return row.Value
			}
			const check = `{"id":"second","action":"recheck_task","preview":true}`
			require.NoError(t, UpdateOption(key, `{"id":"first","action":"apply","channel_ids":[3]}`))
			first := read()
			require.Contains(t, first, `"channel_ids":[3]`)
			require.Contains(t, first, `"requested_at":`)
			require.ErrorIs(t, UpdateOption(key, check), ErrPriceSyncCommandBusy)
			require.ErrorIs(t, UpdateOption(key, ""), ErrPriceSyncCommandBusy)
			require.NoError(t, UpdateOptionsBulk(map[string]string{report: `{"last_command":{"id":"other","ok":true}}`}))
			require.ErrorIs(t, UpdateOptionsBulk(map[string]string{key: check}), ErrPriceSyncCommandBusy)
			require.Equal(t, first, read())
			require.Equal(t, first, common.OptionMap[key])
			require.NoError(t, UpdateOptionsBulk(map[string]string{report: `{"last_command":{"id":"first","ok":false}}`}))
			require.NoError(t, UpdateOption(key, check))
			require.Contains(t, read(), `"preview":true`)
			require.ErrorIs(t, UpdateOption(key, check), ErrPriceSyncCommandBusy)
			expired := fmt.Sprintf(`{"id":"expired","action":"check","requested_at":%d}`, time.Now().Unix()-priceSyncCommandLifetime-5)
			require.Error(t, UpdateOption(key, expired))
			require.Contains(t, read(), `"id":"second"`)
			require.NoError(t, db.Model(&Option{Key: key}).Update("value", expired).Error)
			// Two consoles send requests before the worker reads either one.
			var wg sync.WaitGroup
			results := make(chan error, 2)
			for _, id := range []string{"third", "fourth"} {
				wg.Go(func() { results <- UpdateOption(key, fmt.Sprintf(`{"id":"%s","action":"check"}`, id)) })
			}
			wg.Wait()
			close(results)
			success, busy := 0, 0
			for err := range results {
				switch {
				case err == nil:
					success++
				case errors.Is(err, ErrPriceSyncCommandBusy):
					busy++
				default:
					require.NoError(t, err)
				}
			}
			require.Equal(t, 1, success)
			require.Equal(t, 1, busy)
			require.Equal(t, read(), common.OptionMap[key])
		})
	}
}
