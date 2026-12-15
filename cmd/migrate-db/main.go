// Command migrate-db copies a SQLite database into an empty PostgreSQL
// database. It preserves IDs and bypasses model hooks so encrypted values are
// copied verbatim. Run with both databases backed up first.
package main

import (
	"flag"
	"fmt"
	"log"
	"reflect"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"spearhook/models"
)

var orderedModels = []any{
	&models.User{},
	&models.Robot{},
	&models.Agent{},
	&models.Project{},
	&models.RobotPushLog{},
	&models.ProjectDeployment{},
	&models.AgentTask{},
	&models.ProjectLog{},
	&models.ProjectHealthCheck{},
	&models.Message{},
	&models.Credential{},
	&models.CredentialAccount{},
	&models.CredentialSubmissionEvent{},
	&models.CredentialAttempt{},
	&models.PhishingPage{},
	&models.IPBlacklist{},
	&models.SmtpService{},
	&models.MailCampaign{},
	&models.MailRecipient{},
	&models.MailEvent{},
	&models.MailTemplate{},
	&models.AuditLog{},
	&models.AIProfile{},
	&models.SearchSetting{},
	&models.SearchProfile{},
	&models.HostMetricSample{},
	&models.MailTrackingSetting{},
	&models.InfoGatherJob{},
	&models.InfoGatherFinding{},
	&models.QrRelay{},
	&models.QrRelayFrame{},
	&models.ChatSession{},
	&models.ChatMessage{},
}

func main() {
	sqlitePath := flag.String("sqlite", "./data/fishing.db", "source SQLite database path")
	postgresDSN := flag.String("postgres", "", "target PostgreSQL DSN")
	dryRun := flag.Bool("dry-run", false, "print row counts without writing")
	flag.Parse()

	if *postgresDSN == "" {
		log.Fatal("-postgres DSN is required")
	}
	source, err := gorm.Open(sqlite.Open(*sqlitePath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		log.Fatalf("open sqlite: %v", err)
	}
	target, err := gorm.Open(postgres.Open(*postgresDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		log.Fatalf("open postgres: %v", err)
	}
	if err := models.AutoMigrate(target); err != nil {
		log.Fatalf("migrate postgres: %v", err)
	}

	for _, model := range orderedModels {
		name := target.NamingStrategy.TableName(reflect.TypeOf(model).Elem().Name())
		if !source.Migrator().HasTable(name) {
			continue
		}
		if err := copyTable(source, target, name, *dryRun); err != nil {
			log.Fatalf("copy %s: %v", name, err)
		}
	}
	if !*dryRun {
		if err := copyTable(source, target, "robot_projects", false); err != nil {
			log.Fatalf("copy robot_projects: %v", err)
		}
		for _, model := range orderedModels {
			name := target.NamingStrategy.TableName(reflect.TypeOf(model).Elem().Name())
			if err := resetSequence(target, name); err != nil {
				log.Printf("reset sequence %s: %v", name, err)
			}
		}
	}
	fmt.Println("migration complete")
}

func copyTable(source, target *gorm.DB, table string, dryRun bool) error {
	var sourceCount, targetCount int64
	if err := source.Table(table).Count(&sourceCount).Error; err != nil {
		return err
	}
	if err := target.Table(table).Count(&targetCount).Error; err != nil {
		return err
	}
	if targetCount > 0 {
		return fmt.Errorf("target table %s is not empty (%d rows); refusing to overwrite", table, targetCount)
	}
	if sourceCount == 0 {
		fmt.Printf("%-32s source=0 skipped\n", table)
		return nil
	}
	if dryRun {
		fmt.Printf("%-32s source=%d target-empty\n", table, sourceCount)
		return nil
	}

	var rows []map[string]any
	if err := source.Table(table).Find(&rows).Error; err != nil {
		return err
	}
	allowed, err := targetColumns(target, table)
	if err != nil {
		return err
	}
	for i := range rows {
		for key, value := range rows[i] {
			dbType, ok := allowed[key]
			if !ok {
				delete(rows[i], key)
				continue
			}
			if !strings.Contains(strings.ToUpper(dbType), "BOOL") {
				continue
			}
			switch typed := value.(type) {
			case bool:
				rows[i][key] = typed
			case int64:
				rows[i][key] = typed != 0
			case int:
				rows[i][key] = typed != 0
			case []byte:
				rows[i][key] = string(typed) == "1" || strings.EqualFold(string(typed), "true")
			}
		}
	}
	if err := target.Table(table).CreateInBatches(rows, 100).Error; err != nil {
		return err
	}
	fmt.Printf("%-32s copied=%d\n", table, len(rows))
	return nil
}

func targetColumns(db *gorm.DB, table string) (map[string]string, error) {
	columns, err := db.Migrator().ColumnTypes(table)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(columns))
	for _, column := range columns {
		out[column.Name()] = column.DatabaseTypeName()
	}
	return out, nil
}

func resetSequence(db *gorm.DB, table string) error {
	var sequence *string
	if err := db.Raw("SELECT pg_get_serial_sequence(?, 'id')", table).Scan(&sequence).Error; err != nil {
		return err
	}
	if sequence == nil || *sequence == "" {
		return nil
	}
	sql := fmt.Sprintf(
		`SELECT setval('%s', COALESCE((SELECT MAX(id) FROM %s), 1), (SELECT MAX(id) FROM %s) IS NOT NULL)`,
		*sequence, table, table,
	)
	return db.Exec(sql).Error
}
