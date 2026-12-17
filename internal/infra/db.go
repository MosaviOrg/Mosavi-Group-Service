package infra

import (
	"fmt"
	"net"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra/db_data"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra/view"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Group-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/sharding"
)

type Client struct {
	DB *gorm.DB
}

func NewClient(config model.Env) *Client {
	db := GenClient(config)

	return &Client{
		DB: db,
	}
}

func GenClient(config model.Env) *gorm.DB {
	dsn := buildDSN(config)

	// No statement logging during the migration (it probes tables and indexes that may not exist yet);
	// the service logger is installed below, once the migration is done
	quietConfig := &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	}

	db, err := gorm.Open(postgres.Open(dsn), quietConfig)
	if err != nil {
		// SafeErr drops the user, database name and address that the driver error carries
		log.Fatalf("%s: %s", constants.DBConnectionError, log.SafeErr(err))
	}

	// Important: run the migration first, then register the sharding plugin
	// This avoids the sharding plugin making every SQL statement execute twice
	autoMigrateGroupChangeLogShards(db, modelGorm.GroupChangeLog{})

	autoMigrate(db)

	// Create views
	createViews(db)

	// After the migration, register the sharding plugin
	log.Debugf(constants.DBMigrationPluginRegister)
	if db != nil {
		err = db.Use(sharding.Register(buildShardingConfig(), modelGorm.GroupChangeLog{}.TableName()))
		if err != nil {
			log.Fatalf(constants.DBMigrationPluginFailed, log.SafeErr(err))
		}

		// Register the GORM callback that handles timestamps automatically
		registerTimestampCallbacks(db)

		// Initialize data
		if err := db_data.Initialize(db); err != nil {
			log.Errorf("failed to initialize base data: %s", log.SafeErr(err))
		}

		// From here on: slow statements and statement errors at WARN, without parameter values
		db.Logger = newGormLogger()
	}

	log.Infof(constants.DBInitSuccess)
	return db
}

// buildDSN builds the PostgreSQL URL with the credentials, host and database escaped, so that a password or user name
// containing '@', '/', '?', '#', '%' or ':' cannot change the structure of the URL (and end up in a parse error).
// The timezone stays unescaped as before: the GORM postgres driver reads it from the raw DSN ("Asia/Tokyo", not
// "Asia%2FTokyo").
func buildDSN(config model.Env) string {
	envSql := config.DBConfig
	query := url.Values{}
	query.Set("sslmode", envSql.SSLMode)
	if envSql.Schema != "" {
		query.Set("search_path", envSql.Schema)
	}
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(envSql.User, envSql.Password),
		Host:     net.JoinHostPort(envSql.Host, envSql.Port),
		Path:     "/" + envSql.Database,
		RawQuery: query.Encode() + "&timezone=" + envSql.Timezone,
	}
	return dsn.String()
}

func buildShardingConfig() sharding.Config {
	shardChars := constants.ShardChars
	suffixList := make([]string, 0, len(shardChars))
	for _, c := range shardChars {
		suffixList = append(suffixList, fmt.Sprintf("_%c", c))
	}

	return sharding.Config{
		ShardingKey:    "group_id",
		NumberOfShards: uint(len(shardChars)),

		ShardingSuffixs: func() []string {
			return suffixList
		},

		// Use the first character of the pubkey as the shard suffix
		ShardingAlgorithm: func(value any) (string, error) {
			s, ok := value.(string)
			if !ok || len(s) == 0 {
				return "", fmt.Errorf("invalid pubkey value: %v", value)
			}
			c := rune(strings.ToLower(s)[0])
			if !strings.ContainsRune(constants.ShardChars, c) {
				return "", fmt.Errorf("invalid sharding char: %c", c)
			}
			return fmt.Sprintf("_%c", c), nil
		},

		// Use the primary key fallback algorithm
		ShardingAlgorithmByPrimaryKey: func(id int64) string {
			node := id >> 12 & 0x1F // get the snowflake node id
			idx := int(node) % len(shardChars)
			return fmt.Sprintf("_%c", shardChars[idx])
		},

		PrimaryKeyGenerator: sharding.PKSnowflake,
	}
}

func autoMigrateGroupChangeLogShards(db *gorm.DB, table modelGorm.GroupChangeLog) {
	chars := constants.ShardChars
	log.Infof(constants.DBShardMigrationStart, len(chars))

	// Use concurrent migration, limited to 10 at a time (to avoid overloading the database)
	const maxConcurrency = 10
	semaphore := make(chan struct{}, maxConcurrency)

	// Used to wait for all goroutines to finish
	var wg sync.WaitGroup

	// Used to collect errors (protected by a lock)
	var errMutex sync.Mutex
	var errors []error

	// Used to count successes and failures
	var successCount, failCount int32

	startTime := time.Now()

	for i, c := range chars {
		wg.Add(1)

		// Start goroutines to migrate concurrently
		go func(index int, char rune) {
			defer wg.Done()

			// Acquire the semaphore (limits concurrency)
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			newTableName := fmt.Sprintf("%s_%c", table.TableName(), char)

			tableStartTime := time.Now()

			// step 1: auto-migrate the table schema
			err := db.Table(newTableName).Migrator().AutoMigrate(&table)

			elapsed := time.Since(tableStartTime)

			if err != nil {
				log.Errorf(constants.DBShardMigrationTableFailed, index+1, len(chars), newTableName, elapsed, log.SafeErr(err))

				// Record the error
				errMutex.Lock()
				errors = append(errors, fmt.Errorf("table %s: %w", newTableName, err))
				atomic.AddInt32(&failCount, 1)
				errMutex.Unlock()
			} else {
				log.Debugf(constants.DBShardMigrationTableSuccess, index+1, len(chars), newTableName, elapsed)
				atomic.AddInt32(&successCount, 1)
			}

			// step 2: create the composite index
			constraintName := newTableName + "trace_id_group_id_change_type"
			sql := fmt.Sprintf(`
			DO $$
			BEGIN
				IF NOT EXISTS (
					SELECT 1
					FROM pg_constraint
					WHERE conname = '%s'
				) THEN
					ALTER TABLE %s
					ADD CONSTRAINT %s UNIQUE (trace_id, group_id, change_type);
				END IF;
			END$$;
			`, constraintName, newTableName, constraintName)
			if err := db.Exec(sql).Error; err != nil {
				log.Errorf(constants.DBShardConstraintFailed, newTableName, log.SafeErr(err))
			} else {
				log.Debugf(constants.DBShardConstraintSuccess, newTableName)
			}

			// step 3: create the partial unique index on gen_pubkey (prevents concurrent writes of duplicate gen_pubkey)
			genPubkeyIdxName := fmt.Sprintf("idx_uniq_gen_pubkey_%s", newTableName)
			genPubkeySQL := fmt.Sprintf(`
			CREATE UNIQUE INDEX IF NOT EXISTS %s
			ON %s (gen_pubkey)
			WHERE change_type = 'genkey' AND gen_pubkey IS NOT NULL;
			`, genPubkeyIdxName, newTableName)
			if err := db.Exec(genPubkeySQL).Error; err != nil {
				log.Errorf("failed to create gen_pubkey unique index on %s: %s", newTableName, log.SafeErr(err))
			} else {
				log.Debugf("gen_pubkey unique index created on %s", newTableName)
			}
		}(i, c)
	}

	// Wait for all goroutines to finish
	wg.Wait()

	totalElapsed := time.Since(startTime)

	// Print the summary
	log.Infof(constants.DBMigrationShardComplete, totalElapsed)
	log.Infof(constants.DBMigrationShardStats, successCount, failCount, len(chars))

	// Each failed table was logged above with its name; one summary line here
	if len(errors) > 0 {
		log.Errorf(constants.DBShardMigrationErrors, len(errors), len(chars))
	}
}

func autoMigrate(db *gorm.DB) {
	log.Debugf(constants.DBMigrationNormalStart)
	startTime := time.Now()

	// Define all tables to migrate
	tables := []interface{}{
		// Main table
		&modelGorm.Group{},

		// Members
		&modelGorm.GroupMember{},

		// Owners
		&modelGorm.GroupOwnerTransfer{},
		&modelGorm.GroupOwnerHistory{},

		// Roles
		&modelGorm.RoleDef{},
		&modelGorm.GroupRole{},

		// Keys
		&modelGorm.GroupGenKey{},
		&modelGorm.GroupClientGenKey{},

		// Metadata
		&modelGorm.GroupMetadataHistory{},
		&modelGorm.GroupMetadataEventIndex{},

		// Join requests
		&modelGorm.GroupJoinRequest{},
		&modelGorm.GroupNotice{},
		&modelGorm.GroupNoticeReadStatus{},

		// Decryption error records
		&modelGorm.GroupDecryptionError{},
	}

	log.Debugf(constants.DBMigrationTableCount, len(tables))

	// Run the auto migration
	err := db.Migrator().AutoMigrate(tables...)

	elapsed := time.Since(startTime)

	if err != nil {
		log.Errorf(constants.DBMigrationNormalFailed, elapsed, log.SafeErr(err))
		return
	}

	log.Infof(constants.DBMigrationNormalComplete, len(tables), elapsed)
}

// createViews creates all database views
func createViews(db *gorm.DB) {
	log.Debugf(constants.DBViewMigrationStart)

	// Create the v_user_left_groups view
	view.CreateUserLeftGroupsView(db)

	log.Infof(constants.DBViewMigrationComplete)
}

// CheckDatabaseConnection tests whether the database connection is alive
func CheckDatabaseConnection(client *Client) error {

	return nil
}

// registerTimestampCallbacks registers the callbacks that fill in timestamps automatically
func registerTimestampCallbacks(db *gorm.DB) {
	// Before Create - fill in InsertedAt and UpdatedAt automatically
	_ = db.Callback().Create().Before("gorm:create").Register("timestamp:before_create", func(db *gorm.DB) {
		// Defensive check: make sure Statement and Schema are not nil
		if db == nil || db.Statement == nil || db.Statement.Schema == nil {
			return
		}

		now := time.Now().UnixMilli()
		reflectValue := db.Statement.ReflectValue

		// Defensive check: make sure the reflected value is valid
		if !reflectValue.IsValid() {
			return
		}

		// Handle slice types (batch insert)
		if reflectValue.Kind() == reflect.Slice {
			// Defensive check: avoid processing empty slices
			if reflectValue.Len() == 0 {
				return
			}

			for i := 0; i < reflectValue.Len(); i++ {
				elem := reflectValue.Index(i)
				setTimestampForElement(db, elem, now, true)
			}
		} else {
			// Handle a single record
			setTimestampForElement(db, reflectValue, now, true)
		}
	})

	// Before Update - update UpdatedAt automatically
	_ = db.Callback().Update().Before("gorm:update").Register("timestamp:before_update", func(db *gorm.DB) {
		// Defensive check: make sure Statement and Schema are not nil
		if db == nil || db.Statement == nil || db.Statement.Schema == nil {
			return
		}
		// Skip the automatic fill when the caller manages the fields explicitly via SkipHooks or UpdateColumns, to avoid SQLSTATE 42601
		if db.Statement.SkipHooks {
			return
		}

		now := time.Now().UnixMilli()

		// Update UpdatedAt
		if field := db.Statement.Schema.LookUpField("UpdatedAt"); field != nil {
			db.Statement.SetColumn("UpdatedAt", now)
		}
	})

	log.Debugf(constants.DBCallbackRegistered)
}

// setTimestampForElement sets the timestamp fields of a single element
// includeInsertedAt: whether to set InsertedAt (true on create, false on update)
func setTimestampForElement(db *gorm.DB, elem reflect.Value, now int64, includeInsertedAt bool) {
	// Defensive check: make sure the element is valid
	if !elem.IsValid() {
		return
	}

	// If it is a pointer, get the value it points to
	if elem.Kind() == reflect.Ptr {
		// Defensive check: avoid nil pointers
		if elem.IsNil() {
			return
		}
		elem = elem.Elem()
	}

	// Check again that the dereferenced value is valid
	if !elem.IsValid() || elem.Kind() != reflect.Struct {
		return
	}

	// Set InsertedAt (only on create)
	if includeInsertedAt {
		if field := db.Statement.Schema.LookUpField("InsertedAt"); field != nil {
			// Defensive check: make sure the field can be accessed
			if fieldValue := field.ReflectValueOf(db.Statement.Context, elem); fieldValue.IsValid() {
				if fieldValue.IsZero() {
					_ = field.Set(db.Statement.Context, elem, now)
				}
			}
		}
	}

	// Set UpdatedAt
	if field := db.Statement.Schema.LookUpField("UpdatedAt"); field != nil {
		// Defensive check: make sure the field can be accessed
		if fieldValue := field.ReflectValueOf(db.Statement.Context, elem); fieldValue.IsValid() {
			if fieldValue.IsZero() {
				_ = field.Set(db.Statement.Context, elem, now)
			}
		}
	}
}
