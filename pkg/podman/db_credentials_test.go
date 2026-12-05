package podman

import "testing"

func TestExtractDBPassword(t *testing.T) {
	tests := []struct {
		name     string
		image    string
		env      []string
		cmd      []string
		wantOK   bool
		wantEng  string
		wantPass string
	}{
		{
			name:     "postgres env",
			image:    "docker.io/library/postgres:16-alpine",
			env:      []string{"POSTGRES_USER=app", "POSTGRES_PASSWORD=pg_secret"},
			wantOK:   true,
			wantEng:  "postgresql",
			wantPass: "pg_secret",
		},
		{
			name:     "mariadb env",
			image:    "docker.io/library/mariadb:11",
			env:      []string{"MYSQL_ROOT_PASSWORD=maria_pw"},
			wantOK:   true,
			wantEng:  "mariadb",
			wantPass: "maria_pw",
		},
		{
			name:     "redis REDIS_ARGS",
			image:    "docker.io/redis/redis-stack:latest",
			env:      []string{"REDIS_ARGS=--requirepass redis1234", "HOME=/root"},
			cmd:      []string{"/entrypoint.sh"},
			wantOK:   true,
			wantEng:  "redis",
			wantPass: "redis1234",
		},
		{
			name:     "redis command --requirepass",
			image:    "docker.io/library/redis:7-alpine",
			cmd:      []string{"redis-server", "--appendonly", "yes", "--requirepass=rediscmd_pw"},
			wantOK:   true,
			wantEng:  "redis",
			wantPass: "rediscmd_pw",
		},
		{
			name:     "neo4j auth",
			image:    "docker.io/library/neo4j:5",
			env:      []string{"NEO4J_AUTH=neo4j/graphpass"},
			wantOK:   true,
			wantEng:  "neo4j",
			wantPass: "graphpass",
		},
		{
			name:   "non-database container",
			image:  "docker.io/library/nginx:alpine",
			env:    []string{"NGINX_PORT=80"},
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ExtractDBPassword(tc.image, tc.env, nil, tc.cmd)
			if ok != tc.wantOK {
				t.Fatalf("ExtractDBPassword ok=%v, want %v (got=%+v)", ok, tc.wantOK, got)
			}
			if !ok {
				return
			}
			if got.Engine != tc.wantEng || got.Password != tc.wantPass {
				t.Fatalf("got=%+v, want engine=%s pass=%s", got, tc.wantEng, tc.wantPass)
			}
		})
	}
}
