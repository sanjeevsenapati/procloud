package loadbalancer

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

type stubDBResolver struct {
	clusters map[string]*protocol.DBCluster
}

func (s *stubDBResolver) GetCluster(_ context.Context, id string) (*protocol.DBCluster, error) {
	if c, ok := s.clusters[id]; ok {
		return c, nil
	}
	return nil, fmt.Errorf("cluster %s not found", id)
}

func (s *stubDBResolver) ListClusters(_ context.Context, _ string) ([]*protocol.DBCluster, error) {
	out := make([]*protocol.DBCluster, 0, len(s.clusters))
	for _, c := range s.clusters {
		out = append(out, c)
	}
	return out, nil
}

func allocFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocFreePort: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func startTestHTTPBackend(t *testing.T, tag string) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend %s: %v", tag, err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprintf(w, "backend=%s host=%s path=%s", tag, r.Host, r.URL.Path)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = srv.Close() }
}

func startTestTCPDBBackend(t *testing.T, tag string) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp db %s: %v", tag, err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				_, _ = fmt.Fprintf(conn, "%s:%s", tag, strings.TrimSpace(line))
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = ln.Close() }
}

func TestLiveLBProxy_ContainerPodDatabaseNodePort_PathAndHostRoutes(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := sqlite.Open(sqlite.DefaultConfig(filepath.Join(tmpDir, "lb_proxy_test.db")))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	_ = repo.CreateTenant(ctx, &protocol.Tenant{
		ID: "tnt-default", Name: "Default", Slug: "default-org", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	rt := podman.NewMockRuntime()
	svc := NewService(repo, rt, filepath.Join(tmpDir, "lb_conf"))
	defer svc.StopAllProxies()

	// Real backend servers for Container, Pod, NodePort, and Database
	ctrPort, stopCtr := startTestHTTPBackend(t, "container-app")
	defer stopCtr()
	podPort, stopPod := startTestHTTPBackend(t, "pod-service")
	defer stopPod()
	npPort, stopNP := startTestHTTPBackend(t, "nodeport-service")
	defer stopNP()
	dbPort, stopDB := startTestTCPDBBackend(t, "DB-PRIMARY")
	defer stopDB()

	// Provision Container, Pod, and DBaaS cluster metadata pointing to those real local ports
	if _, err := rt.RunContainer(ctx, podman.RunOptions{
		Name:   "web-ctr-1",
		Image:  "nginx:alpine",
		Ports:  []string{fmt.Sprintf("%d:80", ctrPort)},
		Detach: true,
	}); err != nil {
		t.Fatalf("RunContainer web-ctr-1: %v", err)
	}
	if _, err := rt.CreatePod(ctx, podman.PodCreateOptions{
		Name:  "api-pod-1",
		Ports: []string{fmt.Sprintf("%d:8080", podPort)},
	}); err != nil {
		t.Fatalf("CreatePod api-pod-1: %v", err)
	}
	if _, err := rt.RunContainer(ctx, podman.RunOptions{
		Name:   "np-worker-1",
		Image:  "nginx:alpine",
		Ports:  []string{fmt.Sprintf("%d:80", npPort)},
		Detach: true,
	}); err != nil {
		t.Fatalf("RunContainer np-worker-1: %v", err)
	}

	svc.SetDBaaSService(&stubDBResolver{
		clusters: map[string]*protocol.DBCluster{
			"dbc-pg-1": {
				ID:     "dbc-pg-1",
				Name:   "orders-pg",
				Engine: "postgresql",
				Port:   dbPort,
				Nodes: []*protocol.DBNode{
					{ID: "dbn-1", ClusterID: "dbc-pg-1", Name: "dbaas-orders-pg-node-1", Role: "primary", Port: dbPort, InternalIP: "127.0.0.1"},
				},
			},
		},
	})

	// Create Load Balancer bound to 127.0.0.1
	lb, err := svc.CreateLoadBalancer(ctx, protocol.CreateLoadBalancerRequest{
		TenantID: "tnt-default",
		Name:     "live-edge-lb",
		Type:     "hybrid",
		PublicIP: "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("CreateLoadBalancer: %v", err)
	}

	// Create Pools (Container, Pod, NodePort, Database)
	ctrPool, err := svc.CreatePool(ctx, lb.ID, protocol.CreatePoolRequest{
		Name: "container-pool", Protocol: "HTTP", Algorithm: "round_robin",
	})
	if err != nil {
		t.Fatalf("CreatePool ctr: %v", err)
	}
	podPool, err := svc.CreatePool(ctx, lb.ID, protocol.CreatePoolRequest{
		Name: "pod-pool", Protocol: "HTTP", Algorithm: "least_conn",
	})
	if err != nil {
		t.Fatalf("CreatePool pod: %v", err)
	}
	npPool, err := svc.CreatePool(ctx, lb.ID, protocol.CreatePoolRequest{
		Name: "nodeport-pool", Protocol: "HTTP", Algorithm: "ip_hash",
	})
	if err != nil {
		t.Fatalf("CreatePool np: %v", err)
	}
	dbPool, err := svc.CreatePool(ctx, lb.ID, protocol.CreatePoolRequest{
		Name: "database-pool", Protocol: "TCP", Algorithm: "round_robin",
	})
	if err != nil {
		t.Fatalf("CreatePool db: %v", err)
	}

	// Attach Members: Container (NodePort resolved), Pod, NodePort, and DBaaS Database
	mCtr, err := svc.AttachMember(ctx, lb.ID, ctrPool.ID, protocol.AttachMemberRequest{
		TargetType: "container", TargetRef: "web-ctr-1", Port: ctrPort, Weight: 1,
	})
	if err != nil || mCtr.IP != "127.0.0.1" || mCtr.Port != ctrPort {
		t.Fatalf("AttachMember container unexpected: err=%v m=%+v", err, mCtr)
	}
	mPod, err := svc.AttachMember(ctx, lb.ID, podPool.ID, protocol.AttachMemberRequest{
		TargetType: "pod", TargetRef: "api-pod-1", Port: podPort, Weight: 1,
	})
	if err != nil || mPod.IP != "127.0.0.1" || mPod.Port != podPort {
		t.Fatalf("AttachMember pod unexpected: err=%v m=%+v", err, mPod)
	}
	mNP, err := svc.AttachMember(ctx, lb.ID, npPool.ID, protocol.AttachMemberRequest{
		TargetType: "nodeport", TargetRef: "np-worker-1", Weight: 1,
	})
	if err != nil || mNP.IP != "127.0.0.1" || mNP.Port != npPort {
		t.Fatalf("AttachMember nodeport unexpected: err=%v m=%+v", err, mNP)
	}
	mDB, err := svc.AttachMember(ctx, lb.ID, dbPool.ID, protocol.AttachMemberRequest{
		TargetType: "database", TargetRef: "dbc-pg-1", Weight: 1,
	})
	if err != nil || mDB.IP != "127.0.0.1" || mDB.Port != dbPort {
		t.Fatalf("AttachMember database unexpected: err=%v m=%+v", err, mDB)
	}

	// 1. Path-Based HTTP Listener
	pathLBPort := allocFreePort(t)
	pathListener, err := svc.CreateListener(ctx, lb.ID, protocol.CreateListenerRequest{
		Name: "http-path", Port: pathLBPort, Protocol: "HTTP", DefaultPoolID: ctrPool.ID,
	})
	if err != nil {
		t.Fatalf("CreateListener path: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, lb.ID, pathListener.ID, protocol.CreatePolicyRequest{
		Name: "route-pod-path", RuleType: "PATH_PREFIX", RuleValue: "/pod", TargetPoolID: podPool.ID, Priority: 1,
	}); err != nil {
		t.Fatalf("CreatePolicy /pod: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, lb.ID, pathListener.ID, protocol.CreatePolicyRequest{
		Name: "route-nodeport-path", RuleType: "PATH_PREFIX", RuleValue: "/nodeport", TargetPoolID: npPool.ID, Priority: 1,
	}); err != nil {
		t.Fatalf("CreatePolicy /nodeport: %v", err)
	}

	// 2. Name-Based (Host Header) HTTP Listener
	hostLBPort := allocFreePort(t)
	hostListener, err := svc.CreateListener(ctx, lb.ID, protocol.CreateListenerRequest{
		Name: "http-host", Port: hostLBPort, Protocol: "HTTP", DefaultPoolID: ctrPool.ID,
	})
	if err != nil {
		t.Fatalf("CreateListener host: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, lb.ID, hostListener.ID, protocol.CreatePolicyRequest{
		Name: "route-pod-host", RuleType: "HOST_HEADER", RuleValue: "pod.procloud.local", TargetPoolID: podPool.ID, Priority: 1,
	}); err != nil {
		t.Fatalf("CreatePolicy host pod: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, lb.ID, hostListener.ID, protocol.CreatePolicyRequest{
		Name: "route-np-wildcard-host", RuleType: "HOST_HEADER", RuleValue: "*.np.procloud.local", TargetPoolID: npPool.ID, Priority: 2,
	}); err != nil {
		t.Fatalf("CreatePolicy host wildcard: %v", err)
	}

	// 3. L4 TCP Listener for Database
	dbLBPort := allocFreePort(t)
	if _, err := svc.CreateListener(ctx, lb.ID, protocol.CreateListenerRequest{
		Name: "tcp-pg", Port: dbLBPort, Protocol: "TCP", DefaultPoolID: dbPool.ID,
	}); err != nil {
		t.Fatalf("CreateListener tcp: %v", err)
	}

	// Verify live socket statuses are "listening"
	statuses := svc.GetProxyStatus(lb.ID)
	if len(statuses) != 3 {
		t.Fatalf("expected 3 live proxy listeners, got %+v", statuses)
	}
	for _, st := range statuses {
		if st.Status != "listening" {
			t.Fatalf("listener %s not listening: %+v", st.Name, st)
		}
	}

	beforeMetrics, err := svc.GetMetrics(ctx, lb.ID)
	if err != nil {
		t.Fatalf("GetMetrics before: %v", err)
	}

	client := &http.Client{Timeout: 3 * time.Second}

	// Verify Path-Based Routing
	pathCases := []struct {
		path         string
		wantBackend  string
		wantPoolName string
	}{
		{"/hello", "backend=container-app", "container-pool"},
		{"/pod/status", "backend=pod-service", "pod-pool"},
		{"/nodeport/info", "backend=nodeport-service", "nodeport-pool"},
	}
	for _, tc := range pathCases {
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", pathLBPort, tc.path))
		if err != nil {
			t.Fatalf("GET %s failed: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(body), tc.wantBackend) || resp.Header.Get("X-ProCloud-Pool") != tc.wantPoolName {
			t.Fatalf("path %s routed unexpectedly: status=%d pool=%q body=%q", tc.path, resp.StatusCode, resp.Header.Get("X-ProCloud-Pool"), string(body))
		}
	}

	// Verify Name-Based (Host Header) Routing
	hostCases := []struct {
		host         string
		wantBackend  string
		wantPoolName string
	}{
		{"web.procloud.local", "backend=container-app", "container-pool"},
		{"pod.procloud.local:8080", "backend=pod-service", "pod-pool"},
		{"svc.np.procloud.local", "backend=nodeport-service", "nodeport-pool"},
	}
	for _, tc := range hostCases {
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/", hostLBPort), nil)
		req.Host = tc.host
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Host %s GET failed: %v", tc.host, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(body), tc.wantBackend) || resp.Header.Get("X-ProCloud-Pool") != tc.wantPoolName {
			t.Fatalf("host %s routed unexpectedly: status=%d pool=%q body=%q", tc.host, resp.StatusCode, resp.Header.Get("X-ProCloud-Pool"), string(body))
		}
	}

	// Verify L4 TCP Proxy to Database
	tcpConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", dbLBPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial TCP DB LB port %d failed: %v", dbLBPort, err)
	}
	_, _ = fmt.Fprintln(tcpConn, "SELECT 1;")
	respBytes, err := io.ReadAll(tcpConn)
	_ = tcpConn.Close()
	if err != nil || string(respBytes) != "DB-PRIMARY:SELECT 1;" {
		t.Fatalf("TCP LB response unexpected: err=%v body=%q", err, string(respBytes))
	}

	// Verify live telemetry metrics recorded real traffic delta (3 path + 3 host + 1 tcp = 7 requests)
	var afterMetrics *protocol.LBMetrics
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		afterMetrics, err = svc.GetMetrics(ctx, lb.ID)
		if err != nil {
			t.Fatalf("GetMetrics after: %v", err)
		}
		if afterMetrics.TotalRequests-beforeMetrics.TotalRequests == 7 {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := afterMetrics.TotalRequests - beforeMetrics.TotalRequests; got != 7 {
		t.Fatalf("expected TotalRequests delta=7, got %d (before=%d after=%d)", got, beforeMetrics.TotalRequests, afterMetrics.TotalRequests)
	}
	if got := afterMetrics.Status2xx - beforeMetrics.Status2xx; got != 7 {
		t.Fatalf("expected Status2xx delta=7, got %d (before=%d after=%d)", got, beforeMetrics.Status2xx, afterMetrics.Status2xx)
	}
	if len(afterMetrics.RecentLogs) == 0 || afterMetrics.RecentLogs[0].Method != "TCP" {
		t.Fatalf("expected top recent log entry to be real TCP DB request, got %+v", afterMetrics.RecentLogs)
	}
}
