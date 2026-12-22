package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// MySQL may keep scanning after the driver closes a cancelled connection.
// Pin the connection until cleanup finishes and identify only this search's
// active statement, even if the pool routes the cleanup to a different server.
func withLogSearch(ctx context.Context, search func(*gorm.DB) error) error {
	db := LOG_DB.WithContext(ctx)
	if !common.UsingLogDatabase(common.DatabaseTypeMySQL) || ctx.Done() == nil {
		return search(db)
	}
	return db.Connection(func(conn *gorm.DB) error {
		var connectionID uint64
		if err := conn.Session(&gorm.Session{}).Raw("SELECT CONNECTION_ID()").Scan(&connectionID).Error; err != nil {
			return err
		}
		marker := "log_search_" + common.GetUUID()
		// Connection uses a dedicated sql.Conn, so the unique comment does not
		// create an entry per search in GORM's prepared statement cache.
		tx := conn.Where("1=1 /* " + marker + " */").Session(&gorm.Session{})
		err := search(tx)
		if ctx.Err() == nil {
			return err
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		stopErr := LOG_DB.WithContext(cleanup).Connection(func(control *gorm.DB) error {
			var id uint64
			// The connection number alone is not enough across servers. Only
			// interrupt a statement that still bears our per-request marker.
			lookup := control.Session(&gorm.Session{}).Raw("SELECT ID FROM information_schema.PROCESSLIST WHERE ID = ? AND ID <> CONNECTION_ID() AND DB = DATABASE() AND LOCATE(?, INFO) > 0", connectionID, marker).Scan(&id)
			if lookup.Error != nil || id == 0 {
				return lookup.Error
			}
			return control.Exec(fmt.Sprintf("KILL QUERY %d", id)).Error
		})
		var mysqlErr *mysql.MySQLError
		if stopErr != nil && !(errors.As(stopErr, &mysqlErr) && mysqlErr.Number == 1094) {
			common.SysError(common.LogText("failed to cancel log search: %s", sanitizeDBError(stopErr).Error()))
		}
		return ctx.Err()
	})
}
