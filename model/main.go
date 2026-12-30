package model

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/clickhouse"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var commonGroupCol string
var commonKeyCol string
var commonTrueVal string
var commonFalseVal string

var logKeyCol string
var logGroupCol string

// jsonScanBytes 归一化 json 列的驱动返回值:不同驱动/协议模式下同一列可能
// 以 []byte 或 string 返回,静默丢弃 string 会导致字段被清零而不报错。
func jsonScanBytes(value interface{}) []byte {
	switch v := value.(type) {
	case []byte:
		return v
	case string:
		return []byte(v)
	default:
		return nil
	}
}

func initCol() {
	// init common column names
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		commonGroupCol = `"group"`
		commonKeyCol = `"key"`
		commonTrueVal = "true"
		commonFalseVal = "false"
	} else {
		commonGroupCol = "`group`"
		commonKeyCol = "`key`"
		commonTrueVal = "1"
		commonFalseVal = "0"
	}
	switch common.LogDatabaseType() {
	case common.DatabaseTypePostgreSQL:
		logGroupCol = `"group"`
		logKeyCol = `"key"`
	default:
		logGroupCol = "`group`"
		logKeyCol = "`key`"
	}
}

// LogGroupColumn 返回 logs 表里分组列的引用形式。
// "group" 是保留字，各数据库的引用符不同，且日志库类型可能与主库不同，
// 所以调用方不能自己拼列名。
func LogGroupColumn() string {
	return logGroupCol
}

var DB *gorm.DB

var LOG_DB *gorm.DB

func createRootAccountIfNeed() error {
	var user User
	//if user.Status != common.UserStatusEnabled {
	if err := DB.First(&user).Error; err != nil {
		common.SysLog("no user exists, create a root user for you: username is root, password is 123456")
		hashedPassword, err := common.Password2Hash("123456")
		if err != nil {
			return err
		}
		rootUser := User{
			Username:    "root",
			Password:    hashedPassword,
			Role:        common.RoleRootUser,
			Status:      common.UserStatusEnabled,
			DisplayName: "Root User",
			AccessToken: nil,
			Quota:       100000000,
		}
		DB.Create(&rootUser)
	}
	return nil
}

func CheckSetup() {
	setup := GetSetup()
	if setup == nil {
		// No setup record exists, check if we have a root user
		if RootUserExists() {
			common.SysLog("system is not initialized, but root user exists")
			// Create setup record
			newSetup := Setup{
				Version:       common.Version,
				InitializedAt: time.Now().Unix(),
			}
			err := DB.Create(&newSetup).Error
			if err != nil {
				common.SysLog("failed to create setup record: " + err.Error())
			}
			constant.Setup = true
		} else {
			common.SysLog("system is not initialized and no root user exists")
			constant.Setup = false
		}
	} else {
		// Setup record exists, system is initialized
		common.SysLog("system is already initialized at: " + time.Unix(setup.InitializedAt, 0).String())
		constant.Setup = true
	}
}

func isClickHouseDSN(dsn string) bool {
	return strings.HasPrefix(dsn, "clickhouse://") ||
		strings.HasPrefix(dsn, "tcp://") ||
		strings.HasPrefix(dsn, "http://") ||
		strings.HasPrefix(dsn, "https://")
}

func normalizeClickHouseDSN(dsn string) string {
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Scheme != "https" {
		return dsn
	}
	query := parsed.Query()
	if _, ok := query["secure"]; !ok {
		query.Set("secure", "true")
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}

func chooseDB(envName string, isLog bool) (*gorm.DB, common.DatabaseType, error) {
	dsn := os.Getenv(envName)
	if dsn != "" {
		if isClickHouseDSN(dsn) {
			if !isLog {
				return nil, "", fmt.Errorf("%s does not support ClickHouse; use SQLite, MySQL, or PostgreSQL for the primary database and LOG_SQL_DSN for ClickHouse logs", envName)
			}
			common.SysLog("using ClickHouse as log database")
			db, err := gorm.Open(clickhouse.Open(normalizeClickHouseDSN(dsn)), newGormConfig(false))
			return db, common.DatabaseTypeClickHouse, err
		}
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			// Use PostgreSQL
			common.SysLog("using PostgreSQL as database")
			// 同时关闭 pgx 隐式与 GORM 显式预处理语句:命名 prepared statement 与
			// 事务池代理(PgBouncer/Neon/Supabase)不兼容,会触发 FATAL 08P01/42P05。
			db, err := gorm.Open(postgres.New(postgres.Config{
				DSN:                  dsn,
				PreferSimpleProtocol: true,
			}), newGormConfig(false))
			return db, common.DatabaseTypePostgreSQL, err
		}
		if strings.HasPrefix(dsn, "local") {
			common.SysLog("SQL_DSN not set, using SQLite as database")
			db, err := gorm.Open(sqlite.Open(common.SQLitePath), newGormConfig(true))
			return db, common.DatabaseTypeSQLite, err
		}
		// Use MySQL
		common.SysLog("using MySQL as database")
		// check parseTime
		if !strings.Contains(dsn, "parseTime") {
			if strings.Contains(dsn, "?") {
				dsn += "&parseTime=true"
			} else {
				dsn += "?parseTime=true"
			}
		}
		db, err := gorm.Open(mysql.Open(dsn), newGormConfig(true))
		return db, common.DatabaseTypeMySQL, err
	}
	// Use SQLite
	common.SysLog("SQL_DSN not set, using SQLite as database")
	db, err := gorm.Open(sqlite.Open(common.SQLitePath), newGormConfig(true))
	return db, common.DatabaseTypeSQLite, err
}

func InitDB() (err error) {
	db, dbType, err := chooseDB("SQL_DSN", false)
	if err == nil {
		common.SetMainDatabaseType(dbType)
		if os.Getenv("LOG_SQL_DSN") == "" {
			common.SetLogDatabaseType(dbType)
		}
		initCol()
		if common.DebugEnabled {
			db = db.Debug()
		}
		DB = db
		// MySQL charset/collation startup check: ensure Chinese-capable charset
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			if err := checkMySQLChineseSupport(DB); err != nil {
				panic(err)
			}
		}
		if err := ensureUserQuotaColumns(DB, common.MainDatabaseType()); err != nil {
			return err
		}
		sqlDB, err := DB.DB()
		if err != nil {
			return err
		}
		sqlDB.SetMaxIdleConns(common.GetEnvOrDefault("SQL_MAX_IDLE_CONNS", 100))
		sqlDB.SetMaxOpenConns(common.GetEnvOrDefault("SQL_MAX_OPEN_CONNS", 1000))
		sqlDB.SetConnMaxLifetime(time.Second * time.Duration(common.GetEnvOrDefault("SQL_MAX_LIFETIME", 60)))

		if !common.IsMasterNode {
			return nil
		}
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			//_, _ = sqlDB.Exec("ALTER TABLE channels MODIFY model_mapping TEXT;") // TODO: delete this line when most users have upgraded
		}
		common.SysLog("database migration started")
		err = migrateDB()
		return err
	} else {
		common.FatalLog(err)
	}
	return err
}

func InitLogDB() (err error) {
	if os.Getenv("LOG_SQL_DSN") == "" {
		LOG_DB = DB
		common.SetLogDatabaseType(common.MainDatabaseType())
		initCol()
		return
	}
	db, dbType, err := chooseDB("LOG_SQL_DSN", true)
	if err == nil {
		common.SetLogDatabaseType(dbType)
		initCol()
		if common.DebugEnabled {
			db = db.Debug()
		}
		LOG_DB = db
		// If log DB is MySQL, also ensure Chinese-capable charset
		if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
			if err := checkMySQLChineseSupport(LOG_DB); err != nil {
				panic(err)
			}
		}
		sqlDB, err := LOG_DB.DB()
		if err != nil {
			return err
		}
		sqlDB.SetMaxIdleConns(common.GetEnvOrDefault("SQL_MAX_IDLE_CONNS", 100))
		sqlDB.SetMaxOpenConns(common.GetEnvOrDefault("SQL_MAX_OPEN_CONNS", 1000))
		sqlDB.SetConnMaxLifetime(time.Second * time.Duration(common.GetEnvOrDefault("SQL_MAX_LIFETIME", 60)))

		if !common.IsMasterNode {
			return nil
		}
		common.SysLog("database migration started")
		err = migrateLOGDB()
		return err
	} else {
		common.FatalLog(err)
	}
	return err
}

var userQuotaColumns = []string{"quota", "used_quota", "aff_quota", "aff_history"}

// ensureUserQuotaColumns rejects a legacy 32-bit wallet schema before any
// migrations run. The 64-bit-only build intentionally does not auto-upgrade
// an existing wallet; operators must migrate it explicitly before starting.
func ensureUserQuotaColumns(db *gorm.DB, dbType common.DatabaseType) error {
	if common.GetEnvOrDefaultBool("SKIP_64BIT_QUOTA_SCHEMA_CHECK", false) {
		common.SysLog("SKIP_64BIT_QUOTA_SCHEMA_CHECK=true; skipping user quota schema check")
		return nil
	}
	if db == nil || dbType == common.DatabaseTypeSQLite {
		return nil
	}
	if !db.Migrator().HasTable(&User{}) {
		return nil
	}
	columnTypes, err := db.Migrator().ColumnTypes(&User{})
	if err != nil {
		return fmt.Errorf("failed to inspect users schema: %w", err)
	}
	for _, expected := range userQuotaColumns {
		for _, actual := range columnTypes {
			if !strings.EqualFold(actual.Name(), expected) {
				continue
			}
			dataType := actual.DatabaseTypeName()
			if !is64BitIntegerType(dbType, dataType) {
				return fmt.Errorf("users.%s uses %s; 32-bit is not supported", expected, dataType)
			}
		}
	}
	return nil
}

func is64BitIntegerType(dbType common.DatabaseType, dataType string) bool {
	normalized := strings.ToLower(strings.TrimSpace(dataType))
	switch dbType {
	case common.DatabaseTypeMySQL:
		return normalized == "bigint" || normalized == "unsigned bigint" || normalized == "bigint unsigned"
	case common.DatabaseTypePostgreSQL:
		return normalized == "bigint" || normalized == "int8"
	default:
		return false
	}
}

func migrateDB() error {
	if err := migrateTokenKeyUniqueness(DB); err != nil {
		return err
	}
	// Runs before AutoMigrate(&PrefillGroup{}): without it, GORM's postgres
	// migrator sees any single-column UNIQUE constraint on prefill_groups.name
	// and unconditionally tries to drop its auto-generated canonical name
	// (uni_prefill_groups_name), failing with SQLSTATE 42704 when the actual
	// constraint is named differently (e.g. the legacy idx_prefill_groups_name).
	if err := migratePrefillGroupUniqueness(DB); err != nil {
		return err
	}
	// Migrate price_amount column from float/double to decimal for existing tables
	migrateSubscriptionPlanPriceAmount()
	// Migrate model_limits column from varchar to text for existing tables
	if err := migrateTokenModelLimitsToText(); err != nil {
		return err
	}
	if err := prepareLogBillingEventKeyMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationQuotaAdjustmentIdempotencyMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationNameUniquenessMigration(DB); err != nil {
		return err
	}

	err := DB.AutoMigrate(
		&StudioImageAudit{},
		&StudioImageLease{},
		&Channel{},
		&Token{},
		&User{},
		&UserSession{},
		&AuthFlow{},
		&ExternalIdentityClaim{},
		&PasskeyCredential{},
		&Option{},
		&LoginEncryptionKey{},
		&Redemption{},
		&Ability{},
		&Log{},
		&Midjourney{},
		&TopUp{},
		&QuotaData{},
		&Task{},
		&TaskPlugin{},
		&Model{},
		&Vendor{},
		&PrefillGroup{},
		&Setup{},
		&TwoFA{},
		&TwoFABackupCode{},
		&Checkin{},
		&SubscriptionOrder{},
		&UserSubscription{},
		&SubscriptionPreConsumeRecord{},
		&CustomOAuthProvider{},
		&UserOAuthBinding{},
		&PerfMetric{},
		&CapacityMetric{},
		&ErrorMetric{},
		&ErrorMetricAttempts{},
		&SystemInstance{},
		&SystemTask{},
		&SystemTaskLock{},
		&PriceSheetSnapshot{},
		&PriceSheetDiscount{},
		&CasbinRule{},
		&AuthzRole{},
		&Plugin{},
		&Campaign{},
		&CampaignParticipant{},
		&CampaignReward{},
		&Organization{},
		&OrganizationMember{},
		&OrganizationInvite{},
		&UserAccountContext{},
		&OrganizationDisableRecord{},
		&OrganizationTokenSystemBlocker{},
		&OrganizationIdempotencyRecord{},
		&OrganizationBillingSession{},
		&OrganizationBillingRecord{},
		&OrganizationAuditLog{},
		&OrganizationQuotaAdjustment{},
		&OrganizationJoinRule{},
		&OrganizationExchangeRate{},
		&OrganizationAssetLibrary{},
		&AssetGroup{},
		&Asset{},
	)
	if err != nil {
		return err
	}
	if err := ensureErrorMetricMySQLBinaryCollation(DB); err != nil {
		return err
	}
	// AutoMigrate 之后重跑：此时唯一索引已建，负责校正 MySQL 排序规则并检测重名冲突。
	if err := prepareOrganizationNameUniquenessMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationMemberDisableSourceMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationMemberOrphanRepair(DB); err != nil {
		return err
	}
	if err := migrateVideoPriceUsdToUSD(DB); err != nil {
		return err
	}
	if err := dropLegacyPerfUniqueIndex(); err != nil {
		return err
	}
	if err := InitializeUserAuthVersions(); err != nil {
		return err
	}
	if err := InitializeExternalIdentityClaims(); err != nil {
		return err
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := ensureSubscriptionPlanTableSQLite(); err != nil {
			return err
		}
	} else {
		if err := DB.AutoMigrate(&SubscriptionPlan{}); err != nil {
			return err
		}
	}
	if err := ensureOrganizationBillingIndexes(); err != nil {
		return err
	}
	if err := ensureOrganizationExchangeRateIndexes(DB); err != nil {
		return err
	}
	if err := ensureOrganizationAssetLibraryIndexes(DB); err != nil {
		return err
	}
	return nil
}

func migrateDBFast() error {

	if err := prepareLogBillingEventKeyMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationQuotaAdjustmentIdempotencyMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationNameUniquenessMigration(DB); err != nil {
		return err
	}

	var wg sync.WaitGroup

	migrations := []struct {
		model interface{}
		name  string
	}{
		{&Channel{}, "Channel"},
		{&StudioImageAudit{}, "StudioImageAudit"},
		{&StudioImageLease{}, "StudioImageLease"},
		{&Token{}, "Token"},
		{&User{}, "User"},
		{&UserSession{}, "UserSession"},
		{&AuthFlow{}, "AuthFlow"},
		{&ExternalIdentityClaim{}, "ExternalIdentityClaim"},
		{&PasskeyCredential{}, "PasskeyCredential"},
		{&Option{}, "Option"},
		{&LoginEncryptionKey{}, "LoginEncryptionKey"},
		{&Redemption{}, "Redemption"},
		{&Ability{}, "Ability"},
		{&Log{}, "Log"},
		{&Midjourney{}, "Midjourney"},
		{&TopUp{}, "TopUp"},
		{&QuotaData{}, "QuotaData"},
		{&Task{}, "Task"},
		{&Model{}, "Model"},
		{&Vendor{}, "Vendor"},
		{&PrefillGroup{}, "PrefillGroup"},
		{&Setup{}, "Setup"},
		{&TwoFA{}, "TwoFA"},
		{&TwoFABackupCode{}, "TwoFABackupCode"},
		{&Checkin{}, "Checkin"},
		{&SubscriptionOrder{}, "SubscriptionOrder"},
		{&UserSubscription{}, "UserSubscription"},
		{&SubscriptionPreConsumeRecord{}, "SubscriptionPreConsumeRecord"},
		{&CustomOAuthProvider{}, "CustomOAuthProvider"},
		{&UserOAuthBinding{}, "UserOAuthBinding"},
		{&PerfMetric{}, "PerfMetric"},
		{&CapacityMetric{}, "CapacityMetric"},
		{&ErrorMetric{}, "ErrorMetric"},
		{&ErrorMetricAttempts{}, "ErrorMetricAttempts"},
		{&SystemInstance{}, "SystemInstance"},
		{&SystemTask{}, "SystemTask"},
		{&SystemTaskLock{}, "SystemTaskLock"},
		{&PriceSheetSnapshot{}, "PriceSheetSnapshot"},
		{&PriceSheetDiscount{}, "PriceSheetDiscount"},
		{&Plugin{}, "Plugin"},
		{&Campaign{}, "Campaign"},
		{&CampaignParticipant{}, "CampaignParticipant"},
		{&CampaignReward{}, "CampaignReward"},
		{&Organization{}, "Organization"},
		{&OrganizationMember{}, "OrganizationMember"},
		{&OrganizationInvite{}, "OrganizationInvite"},
		{&UserAccountContext{}, "UserAccountContext"},
		{&OrganizationDisableRecord{}, "OrganizationDisableRecord"},
		{&OrganizationTokenSystemBlocker{}, "OrganizationTokenSystemBlocker"},
		{&OrganizationIdempotencyRecord{}, "OrganizationIdempotencyRecord"},
		{&OrganizationBillingSession{}, "OrganizationBillingSession"},
		{&OrganizationBillingRecord{}, "OrganizationBillingRecord"},
		{&OrganizationAuditLog{}, "OrganizationAuditLog"},
		{&OrganizationQuotaAdjustment{}, "OrganizationQuotaAdjustment"},
		{&OrganizationJoinRule{}, "OrganizationJoinRule"},
		{&OrganizationExchangeRate{}, "OrganizationExchangeRate"},
		{&OrganizationAssetLibrary{}, "OrganizationAssetLibrary"},
	}
	// 动态计算migration数量，确保errChan缓冲区足够大
	errChan := make(chan error, len(migrations))

	for _, m := range migrations {
		wg.Add(1)
		go func(model interface{}, name string) {
			defer wg.Done()
			if err := DB.AutoMigrate(model); err != nil {
				errChan <- fmt.Errorf("failed to migrate %s: %v", name, err)
			}
		}(m.model, m.name)
	}

	// Wait for all migrations to complete
	wg.Wait()
	close(errChan)

	// Check for any errors
	for err := range errChan {
		if err != nil {
			return err
		}
	}
	if err := ensureErrorMetricMySQLBinaryCollation(DB); err != nil {
		return err
	}
	if err := prepareOrganizationNameUniquenessMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationMemberDisableSourceMigration(DB); err != nil {
		return err
	}
	if err := prepareOrganizationMemberOrphanRepair(DB); err != nil {
		return err
	}
	if err := dropLegacyPerfUniqueIndex(); err != nil {
		return err
	}
	if err := InitializeUserAuthVersions(); err != nil {
		return err
	}
	if err := InitializeExternalIdentityClaims(); err != nil {
		return err
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := ensureSubscriptionPlanTableSQLite(); err != nil {
			return err
		}
	} else {
		if err := DB.AutoMigrate(&SubscriptionPlan{}); err != nil {
			return err
		}
	}
	if err := migrateVideoPriceUsdToUSD(DB); err != nil {
		return err
	}
	if err := ensureOrganizationBillingIndexes(); err != nil {
		return err
	}
	if err := ensureOrganizationExchangeRateIndexes(DB); err != nil {
		return err
	}
	if err := ensureOrganizationAssetLibraryIndexes(DB); err != nil {
		return err
	}
	common.SysLog("database migrated")
	return nil
}

// perfIndexExists 按方言检查 perf_metrics 表上指定索引是否存在。
// 全新库从未创建过旧索引，而 MySQL 的 DROP INDEX 不支持 IF EXISTS，
// 删除前须先查存在性（AGENTS.md：方言分支须带跨库兜底）。
// 探测失败时记录告警并按“不存在”处理（跳过删除是安全的失败模式）。
func perfIndexExists(name string) bool {
	var count int64
	var err error
	switch DB.Dialector.Name() {
	case "mysql":
		err = DB.Raw("SELECT count(*) FROM information_schema.statistics WHERE table_schema = DATABASE() AND table_name = 'perf_metrics' AND index_name = ?", name).Scan(&count).Error
	case "postgres":
		err = DB.Raw("SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'perf_metrics' AND indexname = ?", name).Scan(&count).Error
	default: // sqlite
		err = DB.Raw("SELECT count(*) FROM sqlite_master WHERE type='index' AND name=?", name).Scan(&count).Error
	}
	if err != nil {
		common.SysLog(fmt.Sprintf("Warning: failed to probe existence of index %s: %v", name, err))
		return false
	}
	return count > 0
}

// dropLegacyPerfUniqueIndex 删除旧唯一索引（model,group,bucket_ts）。
// AutoMigrate 不删已改名的索引，保留会导致同 (model,group,bucket) 多 channel
// 行写入被旧约束拒绝。先查存在再删，保证幂等：索引不存在时直接成功返回。
func dropLegacyPerfUniqueIndex() error {
	if !perfIndexExists("idx_perf_model_group_bucket") {
		return nil
	}
	switch DB.Dialector.Name() {
	case "mysql":
		return DB.Exec("ALTER TABLE perf_metrics DROP INDEX idx_perf_model_group_bucket").Error
	default: // sqlite / postgres
		return DB.Exec("DROP INDEX IF EXISTS idx_perf_model_group_bucket").Error
	}
}

func migrateLOGDB() error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return migrateClickHouseLogDB()
	}
	if err := prepareLogBillingEventKeyMigration(LOG_DB); err != nil {
		return err
	}
	if err := LOG_DB.AutoMigrate(&Log{}); err != nil {
		return err
	}
	if err := ensureOrganizationBillingLogIndexes(LOG_DB); err != nil {
		return err
	}
	if err := ensureSelfUsageLogIndexes(LOG_DB); err != nil {
		return err
	}
	return ensureTokenUsageLogIndexes(LOG_DB)
}

// ensureOrganizationBillingIndexes 补齐 AutoMigrate 不会重建的多列索引。
// 组织计费按 (billing account, organization, type, 时间) 和责任人聚合，
// 索引缺一就会退化成全表扫描。
func ensureOrganizationBillingIndexes() error {
	if err := ensureOrganizationBillingLogIndexes(DB); err != nil {
		return err
	}
	if err := ensureSelfUsageLogIndexes(DB); err != nil {
		return err
	}
	if err := ensureTokenUsageLogIndexes(DB); err != nil {
		return err
	}
	for _, index := range []string{"idx_tokens_org_scope_responsible"} {
		if err := ensureModelIndex(DB, &Token{}, index); err != nil {
			return err
		}
	}
	for _, index := range []string{"idx_org_members_org_status"} {
		if err := ensureModelIndex(DB, &OrganizationMember{}, index); err != nil {
			return err
		}
	}
	// 用量看板的幂等键同样只能显式建：见 QuotaData 的注释。
	return ensureQuotaDataAccountContextIndex(DB)
}

func ensureOrganizationBillingLogIndexes(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	for _, index := range []string{"idx_logs_org_billing_type_time", "idx_logs_org_billing_responsible_time"} {
		if err := ensureModelIndex(db, &Log{}, index); err != nil {
			return err
		}
	}
	return ensureModelUniqueIndex(db, "logs", "billing_event_key", logBillingEventKeyIndex)
}

// ensureSelfUsageLogIndexes 补齐用量页按 (actor_user_id, 时间) 聚合所需的索引。
// 用量页只用 actor 口径查询，没有这个索引就要扫全表再过滤。
func ensureSelfUsageLogIndexes(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	return ensureModelIndex(db, &Log{}, "idx_logs_actor_created_at")
}

const tokenUsageLogIndex = "idx_logs_token_created"

// ensureTokenUsageLogIndexes 补齐 Key 列表费用列按 (token_id, created_at) 聚合的索引。
// 该索引刻意不写进 Log 的 gorm tag：AutoMigrate 建索引会阻塞写入，而 logs 可能已有
// 百万级行。这里按方言显式、幂等地创建；PostgreSQL 优先 CONCURRENTLY，避免锁写。
func ensureTokenUsageLogIndexes(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&Log{}) {
		return nil
	}
	if db.Migrator().HasIndex(&Log{}, tokenUsageLogIndex) {
		return nil
	}
	var err error
	switch db.Dialector.Name() {
	case "clickhouse":
		return nil
	case "postgres":
		// CONCURRENTLY 不能在事务里执行；只有这一种失败才退化为普通建索引
		// （会锁写，但能完成）。取消/超时等其他失败直接返回，避免在启动路径上
		// 悄悄触发一次阻塞写入的 DDL。
		err = db.Exec("CREATE INDEX CONCURRENTLY IF NOT EXISTS " + tokenUsageLogIndex + " ON logs (token_id, created_at)").Error
		if err != nil && strings.Contains(err.Error(), "cannot run inside a transaction block") {
			err = db.Exec("CREATE INDEX IF NOT EXISTS " + tokenUsageLogIndex + " ON logs (token_id, created_at)").Error
		}
	case "mysql":
		err = db.Exec("CREATE INDEX " + tokenUsageLogIndex + " ON logs (token_id, created_at)").Error
	default: // sqlite
		err = db.Exec("CREATE INDEX IF NOT EXISTS " + tokenUsageLogIndex + " ON logs (token_id, created_at)").Error
	}
	// 多节点同时启动时另一个节点可能已经建好同名索引，重复错误按成功处理。
	if err != nil && db.Migrator().HasIndex(&Log{}, tokenUsageLogIndex) {
		return nil
	}
	return err
}

func ensureModelIndex(db *gorm.DB, model any, index string) error {
	if db.Migrator().HasIndex(model, index) {
		return nil
	}
	return db.Migrator().CreateIndex(model, index)
}

// ensureModelUniqueIndex 显式、幂等地创建唯一索引。等价约束也可以用 uniqueIndex 标签声明，
// 但那会让 SQLite 的 AutoMigrate 在每次启动时重建整张表（glebarez/sqlite 的已知行为），
// 对大表是实打实的启动开销，所以唯一索引统一走这里。
func ensureModelUniqueIndex(db *gorm.DB, table string, column string, index string) error {
	if db == nil || !db.Migrator().HasTable(table) {
		return nil
	}
	if db.Migrator().HasIndex(table, index) {
		return nil
	}
	if db.Dialector.Name() == "sqlite" {
		// glebarez/sqlite 把 sqlite_master 里任何单列唯一索引都解析成该列的
		// UNIQUE 约束，导致 GORM 在 AutoMigrate 时误判并重建整张表。SQLite
		// 接受方括号标识符，这个写法对上述解析器不可见，索引语义不变。
		return db.Exec("CREATE UNIQUE INDEX ? ON ? (?)",
			clause.Column{Name: index},
			clause.Table{Name: table},
			clause.Expr{SQL: "[" + column + "]"},
		).Error
	}
	return db.Exec("CREATE UNIQUE INDEX ? ON ? (?)",
		clause.Column{Name: index},
		clause.Table{Name: table},
		clause.Column{Name: column},
	).Error
}

// ensureModelUniqueMultiColumnIndex 是 ensureModelUniqueIndex 的多列版本。
// 占位符逐个绑定 clause.Column，交给方言去加引用符——表名或列名撞上保留字时，
// 拼字符串的写法会在某一种数据库上悄悄失败。
func ensureModelUniqueMultiColumnIndex(db *gorm.DB, table string, index string, columns ...string) error {
	if db == nil || !db.Migrator().HasTable(table) {
		return nil
	}
	if db.Migrator().HasIndex(table, index) {
		return nil
	}
	placeholders := make([]string, len(columns))
	args := make([]any, 0, len(columns)+2)
	args = append(args, clause.Column{Name: index}, clause.Table{Name: table})
	for i, column := range columns {
		placeholders[i] = "?"
		args = append(args, clause.Column{Name: column})
	}
	return db.Exec("CREATE UNIQUE INDEX ? ON ? ("+strings.Join(placeholders, ", ")+")", args...).Error
}

func migrateClickHouseLogDB() error {
	ttlDays := clickHouseLogTTLDays()
	if err := LOG_DB.Exec(clickHouseLogCreateTableSQL(ttlDays)).Error; err != nil {
		return err
	}
	if err := addClickHouseLogScopeColumns(); err != nil {
		return err
	}
	return syncClickHouseLogTTL(ttlDays)
}

// clickHouseLogScopeColumns 是 ClickHouse 建表语句之外的补充列定义。
// CREATE TABLE IF NOT EXISTS 不会修改既存表，因此已有部署必须靠
// ALTER TABLE ... ADD COLUMN IF NOT EXISTS 补齐组织作用域列。
var clickHouseLogScopeColumns = []struct {
	name string
	ddl  string
}{
	{"scope_type", "String DEFAULT 'personal'"},
	{"scope_id", "Int32 DEFAULT 0"},
	{"billing_account_type", "String DEFAULT 'personal'"},
	{"billing_account_id", "Int32 DEFAULT 0"},
	{"organization_id", "Int32 DEFAULT 0"},
	{"organization_name", "String DEFAULT ''"},
	{"actor_user_id", "Int32 DEFAULT 0"},
	{"creator_user_id", "Int32 DEFAULT 0"},
	{"creator_name", "String DEFAULT ''"},
	{"responsible_user_id", "Int32 DEFAULT 0"},
	{"responsible_name", "String DEFAULT ''"},
	{"organization_billing_session_id", "Int32 DEFAULT 0"},
	{"organization_billing_session_key", "String DEFAULT ''"},
	{"cache_tokens", "Int32 DEFAULT 0"},
	{"usage_source", "String DEFAULT 'text'"},
	{"outcome", "String DEFAULT ''"},
	{"discount_ratio", "Float64 DEFAULT 0"},
	{"billing_event_key", "Nullable(String)"},
}

func addClickHouseLogScopeColumns() error {
	for _, column := range clickHouseLogScopeColumns {
		statement := fmt.Sprintf("ALTER TABLE logs ADD COLUMN IF NOT EXISTS `%s` %s", column.name, column.ddl)
		if err := LOG_DB.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

func clickHouseLogTTLDays() int {
	ttlDays := common.GetEnvOrDefault("LOG_SQL_CLICKHOUSE_TTL_DAYS", 0)
	if ttlDays < 0 {
		return 0
	}
	return ttlDays
}

func clickHouseLogTTLExpression(ttlDays int) string {
	if ttlDays <= 0 {
		return ""
	}
	return fmt.Sprintf("toDateTime(created_at) + INTERVAL %d DAY DELETE", ttlDays)
}

func clickHouseLogTTLClause(ttlDays int) string {
	expression := clickHouseLogTTLExpression(ttlDays)
	if expression == "" {
		return ""
	}
	return "\nTTL " + expression
}

func clickHouseLogCreateTableSQL(ttlDays int) string {
	return fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS logs (
	id Int64 DEFAULT 0,
	user_id Int32 DEFAULT 0,
	created_at Int64 DEFAULT 0,
	type Int32 DEFAULT 0,
	content String DEFAULT '',
	username String DEFAULT '',
	token_name String DEFAULT '',
	model_name String DEFAULT '',
	quota Int32 DEFAULT 0,
	prompt_tokens Int32 DEFAULT 0,
	completion_tokens Int32 DEFAULT 0,
	use_time Int32 DEFAULT 0,
	is_stream UInt8 DEFAULT 0,
	channel_id Int32 DEFAULT 0,
	token_id Int32 DEFAULT 0,
	`+"`group`"+` String DEFAULT '',
	ip String DEFAULT '',
	request_id String DEFAULT '',
	upstream_request_id String DEFAULT '',
	scope_type String DEFAULT 'personal',
	scope_id Int32 DEFAULT 0,
	billing_account_type String DEFAULT 'personal',
	billing_account_id Int32 DEFAULT 0,
	organization_id Int32 DEFAULT 0,
	organization_name String DEFAULT '',
	actor_user_id Int32 DEFAULT 0,
	creator_user_id Int32 DEFAULT 0,
	creator_name String DEFAULT '',
	responsible_user_id Int32 DEFAULT 0,
	responsible_name String DEFAULT '',
	organization_billing_session_id Int32 DEFAULT 0,
	organization_billing_session_key String DEFAULT '',
	cache_tokens Int32 DEFAULT 0,
	usage_source String DEFAULT 'text',
	outcome String DEFAULT '',
	discount_ratio Float64 DEFAULT 0,
	billing_event_key Nullable(String),
	other String DEFAULT ''
)
ENGINE = MergeTree()
PARTITION BY toYYYYMM(toDateTime(created_at))
ORDER BY (created_at, request_id)%s`, clickHouseLogTTLClause(ttlDays))
}

func syncClickHouseLogTTL(ttlDays int) error {
	expression := clickHouseLogTTLExpression(ttlDays)
	if expression != "" {
		return LOG_DB.Exec("ALTER TABLE logs MODIFY TTL " + expression).Error
	}

	hasTTL, err := clickHouseLogTableHasTTL()
	if err != nil {
		return err
	}
	if !hasTTL {
		return nil
	}
	return LOG_DB.Exec("ALTER TABLE logs REMOVE TTL").Error
}

func clickHouseLogTableHasTTL() (bool, error) {
	var createTableSQL string
	if err := LOG_DB.Raw("SHOW CREATE TABLE logs").Scan(&createTableSQL).Error; err != nil {
		return false, err
	}
	return clickHouseCreateTableHasTTL(createTableSQL), nil
}

func clickHouseCreateTableHasTTL(createTableSQL string) bool {
	upperSQL := strings.ToUpper(createTableSQL)
	return strings.Contains(upperSQL, "\nTTL ") || strings.Contains(upperSQL, " TTL ")
}

type sqliteColumnDef struct {
	Name string
	DDL  string
}

func ensureSubscriptionPlanTableSQLite() error {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	tableName := "subscription_plans"
	if !DB.Migrator().HasTable(tableName) {
		createSQL := `CREATE TABLE ` + "`" + tableName + "`" + ` (
` + "`id`" + ` integer,
` + "`title`" + ` varchar(128) NOT NULL,
` + "`subtitle`" + ` varchar(255) DEFAULT '',
` + "`price_amount`" + ` decimal(10,6) NOT NULL,
` + "`currency`" + ` varchar(8) NOT NULL DEFAULT 'USD',
` + "`duration_unit`" + ` varchar(16) NOT NULL DEFAULT 'month',
` + "`duration_value`" + ` integer NOT NULL DEFAULT 1,
` + "`custom_seconds`" + ` bigint NOT NULL DEFAULT 0,
` + "`enabled`" + ` numeric DEFAULT 1,
` + "`sort_order`" + ` integer DEFAULT 0,
` + "`allow_balance_pay`" + ` numeric DEFAULT 1,
` + "`allow_wallet_overflow`" + ` numeric DEFAULT 1,
` + "`stripe_price_id`" + ` varchar(128) DEFAULT '',
` + "`creem_product_id`" + ` varchar(128) DEFAULT '',
` + "`waffo_pancake_product_id`" + ` varchar(128) DEFAULT '',
` + "`max_purchase_per_user`" + ` integer DEFAULT 0,
` + "`upgrade_group`" + ` varchar(64) DEFAULT '',
` + "`downgrade_group`" + ` varchar(64) DEFAULT '',
` + "`total_amount`" + ` bigint NOT NULL DEFAULT 0,
` + "`quota_reset_period`" + ` varchar(16) DEFAULT 'never',
` + "`quota_reset_custom_seconds`" + ` bigint DEFAULT 0,
` + "`created_at`" + ` bigint,
` + "`updated_at`" + ` bigint,
PRIMARY KEY (` + "`id`" + `)
)`
		return DB.Exec(createSQL).Error
	}
	var cols []struct {
		Name string `gorm:"column:name"`
	}
	if err := DB.Raw("PRAGMA table_info(`" + tableName + "`)").Scan(&cols).Error; err != nil {
		return err
	}
	existing := make(map[string]struct{}, len(cols))
	for _, c := range cols {
		existing[c.Name] = struct{}{}
	}
	required := []sqliteColumnDef{
		{Name: "title", DDL: "`title` varchar(128) NOT NULL"},
		{Name: "subtitle", DDL: "`subtitle` varchar(255) DEFAULT ''"},
		{Name: "price_amount", DDL: "`price_amount` decimal(10,6) NOT NULL"},
		{Name: "currency", DDL: "`currency` varchar(8) NOT NULL DEFAULT 'USD'"},
		{Name: "duration_unit", DDL: "`duration_unit` varchar(16) NOT NULL DEFAULT 'month'"},
		{Name: "duration_value", DDL: "`duration_value` integer NOT NULL DEFAULT 1"},
		{Name: "custom_seconds", DDL: "`custom_seconds` bigint NOT NULL DEFAULT 0"},
		{Name: "enabled", DDL: "`enabled` numeric DEFAULT 1"},
		{Name: "sort_order", DDL: "`sort_order` integer DEFAULT 0"},
		{Name: "allow_balance_pay", DDL: "`allow_balance_pay` numeric DEFAULT 1"},
		{Name: "allow_wallet_overflow", DDL: "`allow_wallet_overflow` numeric DEFAULT 1"},
		{Name: "stripe_price_id", DDL: "`stripe_price_id` varchar(128) DEFAULT ''"},
		{Name: "creem_product_id", DDL: "`creem_product_id` varchar(128) DEFAULT ''"},
		{Name: "waffo_pancake_product_id", DDL: "`waffo_pancake_product_id` varchar(128) DEFAULT ''"},
		{Name: "max_purchase_per_user", DDL: "`max_purchase_per_user` integer DEFAULT 0"},
		{Name: "upgrade_group", DDL: "`upgrade_group` varchar(64) DEFAULT ''"},
		{Name: "downgrade_group", DDL: "`downgrade_group` varchar(64) DEFAULT ''"},
		{Name: "total_amount", DDL: "`total_amount` bigint NOT NULL DEFAULT 0"},
		{Name: "quota_reset_period", DDL: "`quota_reset_period` varchar(16) DEFAULT 'never'"},
		{Name: "quota_reset_custom_seconds", DDL: "`quota_reset_custom_seconds` bigint DEFAULT 0"},
		{Name: "created_at", DDL: "`created_at` bigint"},
		{Name: "updated_at", DDL: "`updated_at` bigint"},
	}
	for _, col := range required {
		if _, ok := existing[col.Name]; ok {
			continue
		}
		if err := DB.Exec("ALTER TABLE `" + tableName + "` ADD COLUMN " + col.DDL).Error; err != nil {
			return err
		}
	}
	return nil
}

// migrateTokenModelLimitsToText migrates model_limits column from varchar(1024) to text
// This is safe to run multiple times - it checks the column type first
func migrateTokenModelLimitsToText() error {
	// SQLite uses type affinity, so TEXT and VARCHAR are effectively the same — no migration needed
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}

	tableName := "tokens"
	columnName := "model_limits"

	if !DB.Migrator().HasTable(tableName) {
		return nil
	}

	if !DB.Migrator().HasColumn(&Token{}, columnName) {
		return nil
	}

	var alterSQL string
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		var dataType string
		if err := DB.Raw(`SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&dataType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if dataType == "text" {
			return nil
		}
		alterSQL = fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN %s TYPE text`, tableName, columnName)
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
		var columnType string
		if err := DB.Raw(`SELECT COLUMN_TYPE FROM information_schema.columns
				WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&columnType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if strings.ToLower(columnType) == "text" {
			return nil
		}
		alterSQL = fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s text", tableName, columnName)
	} else {
		return nil
	}

	if alterSQL != "" {
		if err := DB.Exec(alterSQL).Error; err != nil {
			return fmt.Errorf("failed to migrate %s.%s to text: %w", tableName, columnName, err)
		}
		common.SysLog(fmt.Sprintf("Successfully migrated %s.%s to text", tableName, columnName))
	}
	return nil
}

// migrateSubscriptionPlanPriceAmount migrates price_amount column from float/double to decimal(10,6)
// This is safe to run multiple times - it checks the column type first
func migrateSubscriptionPlanPriceAmount() {
	// SQLite doesn't support ALTER COLUMN, and its type affinity handles this automatically
	// Skip early to avoid GORM parsing the existing table DDL which may cause issues
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return
	}

	tableName := "subscription_plans"
	columnName := "price_amount"

	// Check if table exists first
	if !DB.Migrator().HasTable(tableName) {
		return
	}

	// Check if column exists
	if !DB.Migrator().HasColumn(&SubscriptionPlan{}, columnName) {
		return
	}

	var alterSQL string
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		// PostgreSQL: Check if already decimal/numeric
		var dataType string
		if err := DB.Raw(`SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&dataType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if dataType == "numeric" {
			return // Already decimal/numeric
		}
		alterSQL = fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN %s TYPE decimal(10,6) USING %s::decimal(10,6)`,
			tableName, columnName, columnName)
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
		// MySQL: Check if already decimal
		var columnType string
		if err := DB.Raw(`SELECT COLUMN_TYPE FROM information_schema.columns
				WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&columnType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if strings.HasPrefix(strings.ToLower(columnType), "decimal") {
			return // Already decimal
		}
		alterSQL = fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s decimal(10,6) NOT NULL DEFAULT 0",
			tableName, columnName)
	} else {
		return
	}

	if alterSQL != "" {
		if err := DB.Exec(alterSQL).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to migrate %s.%s to decimal: %v", tableName, columnName, err))
		} else {
			common.SysLog(fmt.Sprintf("Successfully migrated %s.%s to decimal(10,6)", tableName, columnName))
		}
	}
}

func closeDB(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	err = sqlDB.Close()
	return err
}

func CloseDB() error {
	if LOG_DB != DB {
		err := closeDB(LOG_DB)
		if err != nil {
			return err
		}
	}
	return closeDB(DB)
}

// checkMySQLChineseSupport ensures the MySQL connection and current schema
// default charset/collation can store Chinese characters. It allows common
// Chinese-capable charsets (utf8mb4, utf8, gbk, big5, gb18030) and panics otherwise.
func checkMySQLChineseSupport(db *gorm.DB) error {
	// 仅检测：当前库默认字符集/排序规则 + 各表的排序规则（隐含字符集）

	// Read current schema defaults
	var schemaCharset, schemaCollation string
	err := db.Raw("SELECT DEFAULT_CHARACTER_SET_NAME, DEFAULT_COLLATION_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = DATABASE()").Row().Scan(&schemaCharset, &schemaCollation)
	if err != nil {
		return fmt.Errorf("读取当前库默认字符集/排序规则失败 / Failed to read schema default charset/collation: %v", err)
	}

	toLower := func(s string) string { return strings.ToLower(s) }
	// Allowed charsets that can store Chinese text
	allowedCharsets := map[string]string{
		"utf8mb4": "utf8mb4_",
		"utf8":    "utf8_",
		"gbk":     "gbk_",
		"big5":    "big5_",
		"gb18030": "gb18030_",
	}
	isChineseCapable := func(cs, cl string) bool {
		csLower := toLower(cs)
		clLower := toLower(cl)
		if prefix, ok := allowedCharsets[csLower]; ok {
			if clLower == "" {
				return true
			}
			return strings.HasPrefix(clLower, prefix)
		}
		// 如果仅提供了排序规则，尝试按排序规则前缀判断
		for _, prefix := range allowedCharsets {
			if strings.HasPrefix(clLower, prefix) {
				return true
			}
		}
		return false
	}

	// 1) 当前库默认值必须支持中文
	if !isChineseCapable(schemaCharset, schemaCollation) {
		return fmt.Errorf("当前库默认字符集/排序规则不支持中文：schema(%s/%s)。请将库设置为 utf8mb4/utf8/gbk/big5/gb18030 / Schema default charset/collation is not Chinese-capable: schema(%s/%s). Please set to utf8mb4/utf8/gbk/big5/gb18030",
			schemaCharset, schemaCollation, schemaCharset, schemaCollation)
	}

	// 2) 所有物理表的排序规则（隐含字符集）必须支持中文
	type tableInfo struct {
		Name      string
		Collation *string
	}
	var tables []tableInfo
	if err := db.Raw("SELECT TABLE_NAME, TABLE_COLLATION FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE'").Scan(&tables).Error; err != nil {
		return fmt.Errorf("读取表排序规则失败 / Failed to read table collations: %v", err)
	}

	var badTables []string
	for _, t := range tables {
		// NULL 或空表示继承库默认设置，已在上面校验库默认，视为通过
		if t.Collation == nil || *t.Collation == "" {
			continue
		}
		cl := *t.Collation
		// 仅凭排序规则判断是否中文可用
		ok := false
		lower := strings.ToLower(cl)
		for _, prefix := range allowedCharsets {
			if strings.HasPrefix(lower, prefix) {
				ok = true
				break
			}
		}
		if !ok {
			badTables = append(badTables, fmt.Sprintf("%s(%s)", t.Name, cl))
		}
	}

	if len(badTables) > 0 {
		// 限制输出数量以避免日志过长
		maxShow := 20
		shown := badTables
		if len(shown) > maxShow {
			shown = shown[:maxShow]
		}
		return fmt.Errorf(
			"存在不支持中文的表，请修复其排序规则/字符集。示例（最多展示 %d 项）：%v / Found tables not Chinese-capable. Please fix their collation/charset. Examples (showing up to %d): %v",
			maxShow, shown, maxShow, shown,
		)
	}
	return nil
}

var (
	lastPingTime time.Time
	pingMutex    sync.Mutex
)

func PingDB() error {
	pingMutex.Lock()
	defer pingMutex.Unlock()

	if time.Since(lastPingTime) < time.Second*10 {
		return nil
	}

	sqlDB, err := DB.DB()
	if err != nil {
		log.Printf("Error getting sql.DB from GORM: %v", err)
		return err
	}

	err = sqlDB.Ping()
	if err != nil {
		log.Printf("Error pinging DB: %v", err)
		return err
	}

	lastPingTime = time.Now()
	common.SysLog("Database pinged successfully")
	return nil
}
