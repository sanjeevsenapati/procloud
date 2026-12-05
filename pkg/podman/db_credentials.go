package podman

import (
	"regexp"
	"strings"
)

// DBCredentialMatch describes a database password discovered from container config.
type DBCredentialMatch struct {
	Engine    string
	Password  string
	SourceKey string
}

type dbEnvRule struct {
	Key    string
	Engine string
}

var dbPasswordEnvRules = []dbEnvRule{
	{Key: "POSTGRES_PASSWORD", Engine: "postgresql"},
	{Key: "POSTGRES_ROOT_PASSWORD", Engine: "postgresql"},
	{Key: "PGPASSWORD", Engine: "postgresql"},
	{Key: "MYSQL_ROOT_PASSWORD", Engine: "mysql"},
	{Key: "MYSQL_PASSWORD", Engine: "mysql"},
	{Key: "MARIADB_ROOT_PASSWORD", Engine: "mariadb"},
	{Key: "MARIADB_PASSWORD", Engine: "mariadb"},
	{Key: "MONGO_INITDB_ROOT_PASSWORD", Engine: "mongodb"},
	{Key: "MONGODB_ROOT_PASSWORD", Engine: "mongodb"},
	{Key: "MONGODB_PASSWORD", Engine: "mongodb"},
	{Key: "REDIS_PASSWORD", Engine: "redis"},
	{Key: "VALKEY_PASSWORD", Engine: "valkey"},
	{Key: "CLICKHOUSE_PASSWORD", Engine: "clickhouse"},
	{Key: "DOCKER_INFLUXDB_INIT_PASSWORD", Engine: "influxdb"},
	{Key: "INFLUXDB_PASSWORD", Engine: "influxdb"},
	{Key: "COUCHDB_PASSWORD", Engine: "couchdb"},
	{Key: "CASSANDRA_PASSWORD", Engine: "cassandra"},
}

var invalidSecretCharRe = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// SanitizeSecretName produces a valid Podman secret name (lowercase, safe characters, <= 64 chars).
func SanitizeSecretName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = invalidSecretCharRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 64 {
		s = strings.TrimRight(s[:64], "-.")
	}
	if s == "" {
		return "db-secret"
	}
	return s
}

// ExtractDBPasswordFromContainer inspects a ContainerStatus for database password env vars or flags.
func ExtractDBPasswordFromContainer(insp *ContainerStatus) (DBCredentialMatch, bool) {
	if insp == nil {
		return DBCredentialMatch{}, false
	}
	return ExtractDBPassword(insp.Image, insp.Env, nil, insp.Command)
}

// ExtractDBPasswordFromRunOptions inspects RunOptions for database password env vars or flags.
func ExtractDBPasswordFromRunOptions(opts RunOptions) (DBCredentialMatch, bool) {
	return ExtractDBPassword(opts.Image, nil, opts.Env, opts.Command)
}

// ExtractDBPassword inspects image, environment variables, and command arguments for database credentials.
func ExtractDBPassword(image string, envSlice []string, envMap map[string]string, cmd []string) (DBCredentialMatch, bool) {
	mergedEnv := make(map[string]string, len(envSlice)+len(envMap))
	for _, entry := range envSlice {
		if idx := strings.IndexByte(entry, '='); idx > 0 {
			mergedEnv[entry[:idx]] = entry[idx+1:]
		}
	}
	for k, v := range envMap {
		mergedEnv[k] = v
	}

	inferredImgEngine := inferDBEngineFromImage(image)

	for _, rule := range dbPasswordEnvRules {
		val := strings.TrimSpace(mergedEnv[rule.Key])
		if val == "" {
			continue
		}
		eng := rule.Engine
		if inferredImgEngine != "" && (eng == "mysql" || eng == "mariadb") {
			eng = inferredImgEngine
		}
		return DBCredentialMatch{
			Engine:    eng,
			Password:  val,
			SourceKey: rule.Key,
		}, true
	}

	if neoAuth := strings.TrimSpace(mergedEnv["NEO4J_AUTH"]); neoAuth != "" && !strings.EqualFold(neoAuth, "none") {
		if idx := strings.IndexByte(neoAuth, '/'); idx >= 0 && idx+1 < len(neoAuth) {
			pw := strings.TrimSpace(neoAuth[idx+1:])
			if pw != "" {
				return DBCredentialMatch{Engine: "neo4j", Password: pw, SourceKey: "NEO4J_AUTH"}, true
			}
		}
	}

	for _, argsKey := range []string{"REDIS_ARGS", "VALKEY_ARGS"} {
		if raw := strings.TrimSpace(mergedEnv[argsKey]); raw != "" {
			if pw, ok := extractFlagValue(strings.Fields(raw), "--requirepass"); ok {
				eng := "redis"
				if argsKey == "VALKEY_ARGS" || inferredImgEngine == "valkey" {
					eng = "valkey"
				}
				return DBCredentialMatch{Engine: eng, Password: pw, SourceKey: argsKey}, true
			}
		}
	}

	if pw, ok := extractFlagValue(cmd, "--requirepass"); ok {
		eng := inferredImgEngine
		if eng == "" {
			eng = "redis"
		}
		return DBCredentialMatch{Engine: eng, Password: pw, SourceKey: "command:--requirepass"}, true
	}

	return DBCredentialMatch{}, false
}

func inferDBEngineFromImage(image string) string {
	low := strings.ToLower(strings.TrimSpace(image))
	switch {
	case strings.Contains(low, "postgres") || strings.Contains(low, "timescale") || strings.Contains(low, "postgis") || strings.Contains(low, "pgvector"):
		return "postgresql"
	case strings.Contains(low, "mariadb"):
		return "mariadb"
	case strings.Contains(low, "mysql") || strings.Contains(low, "percona"):
		return "mysql"
	case strings.Contains(low, "mongo"):
		return "mongodb"
	case strings.Contains(low, "valkey"):
		return "valkey"
	case strings.Contains(low, "redis"):
		return "redis"
	case strings.Contains(low, "clickhouse"):
		return "clickhouse"
	case strings.Contains(low, "neo4j"):
		return "neo4j"
	default:
		return ""
	}
}

func extractFlagValue(args []string, flag string) (string, bool) {
	prefix := flag + "="
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, prefix) {
			val := strings.TrimSpace(strings.TrimPrefix(arg, prefix))
			if val != "" {
				return val, true
			}
		}
		if arg == flag && i+1 < len(args) {
			val := strings.TrimSpace(args[i+1])
			if val != "" && !strings.HasPrefix(val, "-") {
				return val, true
			}
		}
	}
	return "", false
}
