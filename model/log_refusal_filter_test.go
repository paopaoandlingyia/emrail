package model

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestClaudeRefusalLogFilterDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres", "clickhouse"} {
		t.Run(dialect, func(t *testing.T) {
			var db *gorm.DB
			var err error
			if dialect == "sqlite" {
				db, err = gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			} else {
				dsn := os.Getenv("TEST_" + map[string]string{"mysql": "MYSQL", "postgres": "POSTGRES", "clickhouse": "CLICKHOUSE"}[dialect] + "_DSN")
				if dsn == "" {
					t.Skip("test database DSN is not configured")
				}
				t.Setenv("LOG_SQL_DSN", dsn)
				db, _, err = chooseDB("LOG_SQL_DSN", true)
			}
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousLogDB := DB, LOG_DB
			previousLogType := common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetLogDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&Log{}))
				DB, LOG_DB = previousDB, previousLogDB
				common.SetLogDatabaseType(previousLogType)
				initCol()
				require.NoError(t, sqlDB.Close())
			})
			if dialect == "clickhouse" {
				require.NoError(t, db.Exec(clickHouseLogCreateTableSQL(0)).Error)
			} else {
				require.NoError(t, db.AutoMigrate(&Log{}))
			}
			var version string
			versionQuery := "SELECT version()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)

			now := time.Now().Unix()
			rows := []Log{
				{RequestId: "refusal-new", CreatedAt: now, Quota: 20, PromptTokens: 7, CompletionTokens: 3, Other: `{"admin_info":{"reject_reason":"claude_stop_reason=refusal","refusal_category":"cyber"}}`},
				{RequestId: "refusal-legacy", CreatedAt: now - 120, Quota: 30, Other: `{ "admin_info" : { "reject_reason" : "claude_stop_reason=refusal" } }`},
				{RequestId: "normal", CreatedAt: now, Quota: 40, Other: `{}`},
				{RequestId: "empty", CreatedAt: now, Quota: 50},
				{RequestId: "different-rejection", CreatedAt: now, Quota: 60, Other: `{"admin_info":{"reject_reason":"ingress_status=403"}}`},
				{RequestId: "text-lookalike", CreatedAt: now, Quota: 70, Other: `{"description":"claude_stop_reason=refusal","reject_reason":"claude_stop_reason=refusal"}`},
				{RequestId: "prefix-lookalike", CreatedAt: now, Quota: 80, Other: `{"admin_info":{"reject_reason":"claude_stop_reason=refusal_extra"}}`},
				{RequestId: "case-lookalike", CreatedAt: now, Quota: 90, Other: `{"admin_info":{"reject_reason":"CLAUDE_STOP_REASON=REFUSAL"}}`},
				{RequestId: "null", CreatedAt: now, Quota: 100, Other: `{"admin_info":{"reject_reason":null}}`},
			}
			for i := range rows {
				rows[i].Type = LogTypeConsume
				rows[i].UserId = 1
				rows[i].Username = "merchant"
				rows[i].UpstreamAccount = "friend-a"
				rows[i].ModelName = "claude"
			}
			require.NoError(t, db.Create(&rows).Error)
			if dialect != "clickhouse" {
				// Simulate an existing log table, including previously written data.
				require.NoError(t, db.Migrator().DropIndex(&Log{}, "idx_logs_group_time"))
				for range 2 {
					require.NoError(t, db.AutoMigrate(&Log{}))
				}
				require.True(t, db.Migrator().HasIndex(&Log{}, "idx_logs_group_time"))
				// PostgreSQL's GORM driver reports table order instead of index order.
				if dialect != "postgres" {
					indexes, err := db.Migrator().GetIndexes(&Log{})
					require.NoError(t, err)
					var columns []string
					for _, idx := range indexes {
						if idx.Name() == "idx_logs_group_time" {
							columns = idx.Columns()
							break
						}
					}
					assert.Equal(t, []string{"group", "created_at", "id", "type", "quota"}, columns)
				}
			}
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			_, _, err = GetAllLogs(canceled, LogFilter{}, 0, 1, LogCountOnly)
			require.ErrorIs(t, err, context.Canceled)
			for page, requestID := range []string{"refusal-new", "refusal-legacy"} {
				logs, total, err := GetAllLogs(t.Context(), LogFilter{StartTimestamp: now - 300, EndTimestamp: now + 1, ModelName: "claude", Username: "merchant", UpstreamAccount: "friend-a", RefusedOnly: true}, page, 1, LogPageExact)
				require.NoError(t, err)
				assert.Equal(t, int64(2), total)
				require.Len(t, logs, 1)
				assert.Equal(t, requestID, logs[0].RequestId)
			}
			logs, total, err := GetAllLogs(t.Context(), LogFilter{Type: LogTypeConsume, StartTimestamp: now - 300, EndTimestamp: now + 1, RefusedOnly: true}, 2, 1, LogPageExact)
			require.NoError(t, err)
			assert.Equal(t, int64(2), total)
			assert.Empty(t, logs)
			_, total, err = GetAllLogs(t.Context(), LogFilter{Type: LogTypeConsume}, 0, 20, LogPageExact)
			require.NoError(t, err)
			assert.Equal(t, int64(len(rows)), total)
			_, total, err = GetAllLogs(t.Context(), LogFilter{Type: LogTypeConsume, StartTimestamp: now - 60, EndTimestamp: now + 1, RefusedOnly: true}, 0, 20, LogPageExact)
			require.NoError(t, err)
			assert.Equal(t, int64(1), total)
			_, total, err = GetAllLogs(t.Context(), LogFilter{Type: LogTypeConsume, RequestId: "normal", RefusedOnly: true}, 0, 20, LogPageExact)
			require.NoError(t, err)
			assert.Zero(t, total)
			stat, err := SumUsedQuota(t.Context(), LogFilter{StartTimestamp: now - 300, EndTimestamp: now + 1, ModelName: "claude", Username: "merchant", UpstreamAccount: "friend-a", RefusedOnly: true})
			require.NoError(t, err)
			assert.Equal(t, Stat{Quota: 50, Rpm: 1, Tpm: 10}, stat)
			stat, err = SumUsedQuota(t.Context(), LogFilter{UpstreamAccount: "missing-account", RefusedOnly: true})
			require.NoError(t, err)
			assert.Equal(t, Stat{}, stat)
		})
	}
}

// A pending GET_LOCK makes the server-side query observable without relying on
// row counts, scan speed, or the client driver reporting cancellation.
func TestMySQLLogSearchCancellation(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not configured")
	}
	db, _, err := chooseDB("TEST_MYSQL_DSN", true)
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	previous, previousType := LOG_DB, common.LogDatabaseType()
	LOG_DB = db
	common.SetLogDatabaseType(common.DatabaseTypeMySQL)
	defer func() { LOG_DB = previous; common.SetLogDatabaseType(previousType); require.NoError(t, pool.Close()) }()
	holder, err := pool.Conn(t.Context())
	require.NoError(t, err)
	defer holder.Close()
	name := "search_" + common.GetUUID()
	var held int
	require.NoError(t, holder.QueryRowContext(t.Context(), "SELECT GET_LOCK(?,0)", name).Scan(&held))
	require.Equal(t, 1, held)
	defer holder.ExecContext(t.Context(), "SELECT RELEASE_LOCK(?)", name)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- withLogSearch(ctx, func(tx *gorm.DB) error {
			var result int
			return tx.Table("(SELECT 1 AS n) AS probe").Select("GET_LOCK(?, 15)", name).Row().Scan(&result)
		})
	}()
	waiting := func() bool {
		var n int
		err := holder.QueryRowContext(t.Context(), "SELECT count(*) FROM information_schema.PROCESSLIST WHERE ID<>CONNECTION_ID() AND LOCATE(?,INFO)>0", name).Scan(&n)
		require.NoError(t, err)
		return n > 0
	}
	require.Eventually(t, waiting, 3*time.Second, 10*time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	require.Eventually(t, func() bool { return !waiting() }, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, holder.QueryRowContext(t.Context(), "SELECT IS_USED_LOCK(?)=CONNECTION_ID()", name).Scan(&held))
	assert.Equal(t, 1, held)
}
