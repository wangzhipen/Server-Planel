package appcenter

import "testing"

// Under the broker no capability is left for an entrypoint's chown.
func TestBrokerProfileRunsDatabasesAsTheirOwnUser(t *testing.T) {
	redis := composeService{}
	applyBrokerProfile("redis", &redis)
	if redis.User != "999:999" {
		t.Fatalf("redis = %+v", redis)
	}
	postgres := composeService{Volumes: []string{"./data:/var/lib/postgresql/data"}}
	applyBrokerProfile("postgresql", &postgres)
	if postgres.User != "999:999" || postgres.Environment["PGDATA"] != "/var/lib/postgresql/data/pgdata" || len(postgres.Volumes) != 2 || postgres.Volumes[1] != "./data:/var/run/postgresql" {
		t.Fatalf("postgres = %+v", postgres)
	}
	nginx := composeService{}
	applyBrokerProfile("nginx", &nginx)
	if nginx.User != "" {
		t.Fatalf("nginx keeps its own profile: %+v", nginx)
	}
}
