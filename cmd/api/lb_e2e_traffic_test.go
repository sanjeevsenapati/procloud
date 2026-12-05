package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

func apiJSON(t *testing.T, srv http.Handler, token, method, path string, body any) (int, []byte) {
	t.Helper()
	var buf io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s: %v", method, path, err)
		}
		buf = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func startEchoHTTP(t *testing.T, label string) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen %s: %v", label, err)
	}
	s := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, "%s|%s|%s", label, r.Host, r.URL.Path)
		}),
	}
	go func() { _ = s.Serve(ln) }()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = s.Close() }
}

func TestLoadBalancerAndDBaaSQuery_REST_EndToEnd(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_lb_e2e.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	rt := podman.NewMockRuntime()
	srv := NewServer(db, repo, rt)
	defer srv.lbSvc.StopAllProxies()

	ctx := context.Background()
	admin, _ := srv.authSvc.CreateUserWithOrg(ctx, "e2eadmin", "e2e@procloud.local", "AdminPass123!", protocol.RoleSuperAdmin, "tnt-default", "E2E Admin")
	token, _, _ := srv.authSvc.Login(ctx, admin.Username, "AdminPass123!")

	// 1. Start real HTTP backends (container, pod, nodeport) and TCP DB listener
	ctrPort, stopCtr := startEchoHTTP(t, "CTR")
	defer stopCtr()
	podPort, stopPod := startEchoHTTP(t, "POD")
	defer stopPod()
	npPort, stopNP := startEchoHTTP(t, "NP")
	defer stopNP()

	dbLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock db: %v", err)
	}
	defer dbLn.Close()
	dbMockPort := dbLn.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := dbLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				line, _ := r.ReadString('\n')
				_, _ = fmt.Fprintf(conn, "DB-RESP:%s", strings.TrimSpace(line))
			}(c)
		}
	}()

	// Register Container + Pod in runtime
	_, _ = rt.RunContainer(ctx, podman.RunOptions{Name: "e2e-ctr", Image: "nginx:alpine", Ports: []string{fmt.Sprintf("%d:80", ctrPort)}, Detach: true})
	_, _ = rt.CreatePod(ctx, podman.PodCreateOptions{Name: "e2e-pod", Ports: []string{fmt.Sprintf("%d:8080", podPort)}})

	// 2. Provision DBaaS PostgreSQL cluster and verify Query Executor API works!
	code, rawDB := apiJSON(t, srv, token, "POST", "/api/v1/dbaas/clusters", protocol.CreateDBClusterRequest{
		Name: "e2e-pg", Engine: "postgresql", Topology: "single", Port: dbMockPort, EnableDNS: true,
	})
	if code != http.StatusCreated {
		t.Fatalf("create DB cluster failed %d: %s", code, rawDB)
	}
	var dbCluster protocol.DBCluster
	_ = json.Unmarshal(rawDB, &dbCluster)

	code, rawQ := apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/dbaas/clusters/%s/query", dbCluster.ID), map[string]string{
		"command": "SELECT version();",
	})
	if code != http.StatusOK {
		t.Fatalf("DB query endpoint failed %d: %s", code, rawQ)
	}
	var qResp map[string]any
	_ = json.Unmarshal(rawQ, &qResp)
	if qResp["ok"] != true || !strings.Contains(fmt.Sprint(qResp["output"]), "PostgreSQL") {
		t.Fatalf("unexpected DBaaS Query Executor response: %+v", qResp)
	}

	// 3. Create LoadBalancer + Pools + Container/Pod/NodePort/Database Members + Path & Host Listeners via REST
	code, rawLB := apiJSON(t, srv, token, "POST", "/api/v1/loadbalancers", protocol.CreateLoadBalancerRequest{
		Name: "e2e-hybrid-lb", Type: "hybrid", PublicIP: "127.0.0.1",
	})
	if code != http.StatusCreated {
		t.Fatalf("create LB failed %d: %s", code, rawLB)
	}
	var lb protocol.LoadBalancer
	_ = json.Unmarshal(rawLB, &lb)

	createPool := func(name, proto string) string {
		c, b := apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/loadbalancers/%s/pools", lb.ID), protocol.CreatePoolRequest{
			Name: name, Protocol: proto, Algorithm: "round_robin",
		})
		if c != http.StatusCreated {
			t.Fatalf("create pool %s failed %d: %s", name, c, b)
		}
		var p protocol.LBPool
		_ = json.Unmarshal(b, &p)
		return p.ID
	}
	pCtr := createPool("ctr-pool", "HTTP")
	pPod := createPool("pod-pool", "HTTP")
	pNP := createPool("np-pool", "HTTP")
	pDB := createPool("db-pool", "TCP")

	attach := func(poolID string, req protocol.AttachMemberRequest) {
		c, b := apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/loadbalancers/%s/pools/%s/members", lb.ID, poolID), req)
		if c != http.StatusCreated {
			t.Fatalf("attach member %+v failed %d: %s", req, c, b)
		}
	}
	attach(pCtr, protocol.AttachMemberRequest{TargetType: "container", TargetRef: "e2e-ctr", Port: ctrPort})
	attach(pPod, protocol.AttachMemberRequest{TargetType: "pod", TargetRef: "e2e-pod", Port: podPort})
	attach(pNP, protocol.AttachMemberRequest{TargetType: "nodeport", TargetRef: fmt.Sprintf("%d", npPort)})
	attach(pDB, protocol.AttachMemberRequest{TargetType: "database", TargetRef: dbCluster.ID})

	freePort := func() int {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		p := l.Addr().(*net.TCPAddr).Port
		_ = l.Close()
		return p
	}
	l7Port := freePort()
	tcpPort := freePort()

	c, rawL7 := apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/loadbalancers/%s/listeners", lb.ID), protocol.CreateListenerRequest{
		Name: "http-ingress", Port: l7Port, Protocol: "HTTP", DefaultPoolID: pCtr,
	})
	if c != http.StatusCreated {
		t.Fatalf("create L7 listener failed %d: %s", c, rawL7)
	}
	var l7 protocol.LBListener
	_ = json.Unmarshal(rawL7, &l7)

	c, _ = apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/loadbalancers/%s/listeners", lb.ID), protocol.CreateListenerRequest{
		Name: "db-tcp", Port: tcpPort, Protocol: "TCP", DefaultPoolID: pDB,
	})
	if c != http.StatusCreated {
		t.Fatalf("create TCP listener failed %d", c)
	}

	// Path-Based Routes + Name-Based (Host Header) Route on same L7 listener
	_, _ = apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/loadbalancers/%s/listeners/%s/policies", lb.ID, l7.ID), protocol.CreatePolicyRequest{
		Name: "path-pod", RuleType: "PATH_PREFIX", RuleValue: "/pod", TargetPoolID: pPod, Priority: 1,
	})
	_, _ = apiJSON(t, srv, token, "POST", fmt.Sprintf("/api/v1/loadbalancers/%s/listeners/%s/policies", lb.ID, l7.ID), protocol.CreatePolicyRequest{
		Name: "host-nodeport", RuleType: "HOST_HEADER", RuleValue: "node.e2e.local", TargetPoolID: pNP, Priority: 2,
	})

	// Check proxy-status API
	code, rawPS := apiJSON(t, srv, token, "GET", fmt.Sprintf("/api/v1/loadbalancers/%s/proxy-status", lb.ID), nil)
	if code != http.StatusOK || !strings.Contains(string(rawPS), `"listening"`) {
		t.Fatalf("unexpected proxy-status %d: %s", code, rawPS)
	}

	// Verify live HTTP traffic: default -> CTR, path /pod -> POD, Host node.e2e.local -> NP
	hc := &http.Client{Timeout: 3 * time.Second}
	r1, _ := hc.Get(fmt.Sprintf("http://127.0.0.1:%d/index.html", l7Port))
	b1, _ := io.ReadAll(r1.Body)
	_ = r1.Body.Close()
	if !strings.HasPrefix(string(b1), "CTR|") {
		t.Fatalf("expected CTR default backend, got %q", string(b1))
	}

	r2, _ := hc.Get(fmt.Sprintf("http://127.0.0.1:%d/pod/check", l7Port))
	b2, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if !strings.HasPrefix(string(b2), "POD|") {
		t.Fatalf("expected POD path-based backend, got %q", string(b2))
	}

	reqHost, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/", l7Port), nil)
	reqHost.Host = "node.e2e.local"
	r3, _ := hc.Do(reqHost)
	b3, _ := io.ReadAll(r3.Body)
	_ = r3.Body.Close()
	if !strings.HasPrefix(string(b3), "NP|") {
		t.Fatalf("expected NP name-based backend, got %q", string(b3))
	}

	// Verify live TCP DB traffic
	tc, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", tcpPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial TCP LB: %v", err)
	}
	_, _ = fmt.Fprintln(tc, "PING")
	tcpOut, _ := io.ReadAll(tc)
	_ = tc.Close()
	if string(tcpOut) != "DB-RESP:PING" {
		t.Fatalf("expected DB-RESP:PING, got %q", string(tcpOut))
	}
}
