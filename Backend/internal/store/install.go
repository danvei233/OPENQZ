package store

import "errors"

var ErrDatabaseInUse = errors.New("目标数据库已有表，请选择专用空库")

// Check before AutoMigrate: even opening an existing database via Open can change it.
func CheckEmptyDatabase(driver, dsn string, key []byte) error {
	s, err := openConnection(driver, dsn, key)
	if err != nil {
		return err
	}
	defer s.Close()
	tables, err := s.db.Migrator().GetTables()
	if err != nil {
		return err
	}
	if len(tables) > 0 {
		return ErrDatabaseInUse
	}
	return nil
}
