package loadbalancer

import (
	"context"
	"crypto/tls"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"procloud.io/procloud/pkg/protocol"
)

// DBaaSClusterResolver resolves managed database cluster endpoints for LBaaS upstream attachment.
type DBaaSClusterResolver interface {
	GetCluster(ctx context.Context, id string) (*protocol.DBCluster, error)
	ListClusters(ctx context.Context, tenantID string) ([]*protocol.DBCluster, error)
}

// ListenerProxyStatus describes the runtime socket status of an LB listener.
type ListenerProxyStatus struct {
	ListenerID string `json:"listener_id"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Port       int    `json:"port"`
	ListenAddr string `json:"listen_addr"`
	Status     string `json:"status"` // "listening", "error", "stopped"
	Error      string `json:"error,omitempty"`
}

type activeListenerProxy struct {
	listenerID string
	name       string
	protocol   string
	port       int
	listenAddr string
	certPath   string
	keyPath    string
	status     string
	errMsg     string

	netLn   net.Listener
	httpSrv *http.Server
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

type lbRuntimeProxy struct {
	lbID      string
	snap      atomic.Value // holds *protocol.LoadBalancer
	mu        sync.Mutex
	listeners map[string]*activeListenerProxy
	rrCounter uint64
	activeCon sync.Map // memberID -> *int64
}

func (p *activeListenerProxy) stop() {
	if p.cancel != nil {
		p.cancel()
	}
	if p.httpSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_ = p.httpSrv.Shutdown(ctx)
		cancel()
	}
	if p.netLn != nil {
		_ = p.netLn.Close()
	}
	p.wg.Wait()
	p.status = "stopped"
}

// SetDBaaSService wires the DBaaS manager so LBaaS pools can target database clusters directly.
func (s *Service) SetDBaaSService(dbaasSvc DBaaSClusterResolver) {
	s.dbaasSvc = dbaasSvc
}

// StopAllProxies gracefully shuts down all embedded HTTP/HTTPS/TCP load balancer listeners.
func (s *Service) StopAllProxies() {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	for id, rp := range s.activeProxies {
		rp.mu.Lock()
		for _, ln := range rp.listeners {
			ln.stop()
		}
		rp.listeners = make(map[string]*activeListenerProxy)
		rp.mu.Unlock()
		delete(s.activeProxies, id)
	}
}

// GetProxyStatus returns the live runtime listener bind statuses for a LoadBalancer.
func (s *Service) GetProxyStatus(lbID string) []ListenerProxyStatus {
	s.proxyMu.Lock()
	rp := s.activeProxies[lbID]
	s.proxyMu.Unlock()
	if rp == nil {
		return []ListenerProxyStatus{}
	}
	rp.mu.Lock()
	defer rp.mu.Unlock()
	out := make([]ListenerProxyStatus, 0, len(rp.listeners))
	for _, ln := range rp.listeners {
		out = append(out, ListenerProxyStatus{
			ListenerID: ln.listenerID,
			Name:       ln.name,
			Protocol:   ln.protocol,
			Port:       ln.port,
			ListenAddr: ln.listenAddr,
			Status:     ln.status,
			Error:      ln.errMsg,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

// SyncAllProxies starts live runtime listeners for all active load balancers stored in SQLite.
func (s *Service) SyncAllProxies(ctx context.Context) {
	lbs, err := s.repo.ListLoadBalancers(ctx, "")
	if err != nil {
		return
	}
	for _, lb := range lbs {
		full, err := s.repo.GetLoadBalancerByID(ctx, lb.ID)
		if err == nil && full != nil {
			s.syncLBProxies(full)
		}
	}
}

func (s *Service) stopLBProxy(lbID string) {
	s.proxyMu.Lock()
	rp := s.activeProxies[lbID]
	delete(s.activeProxies, lbID)
	s.proxyMu.Unlock()
	if rp == nil {
		return
	}
	rp.mu.Lock()
	for _, ln := range rp.listeners {
		ln.stop()
	}
	rp.listeners = nil
	rp.mu.Unlock()
}

func resolveListenHost(publicIP string) string {
	ip := strings.TrimSpace(publicIP)
	if ip == "" || ip == "0.0.0.0" || ip == "::" {
		return "0.0.0.0"
	}
	if ip == "127.0.0.1" || ip == "localhost" {
		return "127.0.0.1"
	}
	// Check whether the configured PublicIP actually belongs to a local interface.
	ifaces, err := net.InterfaceAddrs()
	if err == nil {
		for _, a := range ifaces {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.String() == ip {
				return ip
			}
		}
	}
	return ip
}

func (s *Service) syncLBProxies(lb *protocol.LoadBalancer) {
	if lb == nil {
		return
	}
	if strings.EqualFold(lb.Status, "stopped") || strings.EqualFold(lb.Status, "inactive") {
		s.stopLBProxy(lb.ID)
		return
	}

	s.proxyMu.Lock()
	if s.activeProxies == nil {
		s.activeProxies = make(map[string]*lbRuntimeProxy)
	}
	rp := s.activeProxies[lb.ID]
	if rp == nil {
		rp = &lbRuntimeProxy{
			lbID:      lb.ID,
			listeners: make(map[string]*activeListenerProxy),
		}
		s.activeProxies[lb.ID] = rp
	}
	rp.snap.Store(lb)
	s.proxyMu.Unlock()

	rp.mu.Lock()
	defer rp.mu.Unlock()

	desired := make(map[string]*protocol.LBListener, len(lb.Listeners))
	for _, l := range lb.Listeners {
		desired[l.ID] = l
	}

	// Stop removed listeners or ones whose port/protocol/cert changed.
	for lid, cur := range rp.listeners {
		l, ok := desired[lid]
		if !ok {
			cur.stop()
			delete(rp.listeners, lid)
			continue
		}
		var wantCert, wantKey string
		if strings.EqualFold(l.Protocol, "HTTPS") {
			wantCert, wantKey = s.getCertificatePaths(lb, l)
		}
		if cur.port != l.Port || !strings.EqualFold(cur.protocol, l.Protocol) ||
			cur.certPath != wantCert || cur.keyPath != wantKey || cur.status != "listening" {
			cur.stop()
			delete(rp.listeners, lid)
		}
	}

	// Start missing listeners.
	for _, l := range lb.Listeners {
		if _, exists := rp.listeners[l.ID]; exists {
			continue
		}
		rp.listeners[l.ID] = s.startListenerProxy(lb, l, rp)
	}
}

func (s *Service) startListenerProxy(lb *protocol.LoadBalancer, l *protocol.LBListener, rp *lbRuntimeProxy) *activeListenerProxy {
	proto := strings.ToUpper(strings.TrimSpace(l.Protocol))
	if proto == "" {
		proto = "HTTP"
	}
	ctx, cancel := context.WithCancel(context.Background())
	ap := &activeListenerProxy{
		listenerID: l.ID,
		name:       l.Name,
		protocol:   proto,
		port:       l.Port,
		cancel:     cancel,
	}

	host := resolveListenHost(lb.PublicIP)
	addr := fmt.Sprintf("%s:%d", host, l.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// On macOS / dev workstations where virtual VIPs (e.g. 10.x or 192.168.x) are not assigned locally,
		// avoid colliding with privileged/test ports (<1024) but allow unprivileged virtual VIP listeners to bind 127.0.0.1.
		if l.Port >= 1024 && host != "127.0.0.1" && host != "0.0.0.0" {
			fallbackAddr := fmt.Sprintf("127.0.0.1:%d", l.Port)
			if fln, ferr := net.Listen("tcp", fallbackAddr); ferr == nil {
				ln = fln
				addr = fallbackAddr
				err = nil
			}
		}
	}
	if err != nil {
		ap.listenAddr = addr
		ap.status = "error"
		ap.errMsg = err.Error()
		cancel()
		return ap
	}

	ap.listenAddr = ln.Addr().String()
	ap.netLn = ln
	ap.status = "listening"

	if proto == "TCP" || proto == "UDP" {
		ap.wg.Add(1)
		go func() {
			defer ap.wg.Done()
			s.serveTCPListener(ctx, lb.ID, l.ID, ln, rp)
		}()
		return ap
	}

	// HTTP / HTTPS Layer 7 Reverse Proxy
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveHTTPRequest(lb.ID, l.ID, rp, w, r)
	})

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	if proto == "HTTPS" {
		certPath, keyPath := s.getCertificatePaths(lb, l)
		ap.certPath = certPath
		ap.keyPath = keyPath
		cert, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			_ = ln.Close()
			ap.netLn = nil
			ap.status = "error"
			ap.errMsg = fmt.Sprintf("failed loading TLS cert (%s): %v", certPath, err)
			cancel()
			return ap
		}
		srv.TLSConfig = &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}
		ln = tls.NewListener(ln, srv.TLSConfig)
		ap.netLn = ln
	}

	ap.httpSrv = srv
	ap.wg.Add(1)
	go func() {
		defer ap.wg.Done()
		_ = srv.Serve(ln)
	}()

	return ap
}

func (s *Service) serveHTTPRequest(lbID, listenerID string, rp *lbRuntimeProxy, w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	lbAny := rp.snap.Load()
	lb, _ := lbAny.(*protocol.LoadBalancer)
	if lb == nil {
		http.Error(w, "load balancer configuration unavailable", http.StatusServiceUnavailable)
		return
	}

	var listener *protocol.LBListener
	for _, l := range lb.Listeners {
		if l.ID == listenerID {
			listener = l
			break
		}
	}
	if listener == nil {
		http.Error(w, "listener not found", http.StatusServiceUnavailable)
		return
	}

	clientIP := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		clientIP = h
	}

	// Handle HTTP -> HTTPS redirect
	if strings.EqualFold(listener.Protocol, "HTTP") && listener.HTTPRedirect {
		targetHost := r.Host
		if h, _, err := net.SplitHostPort(targetHost); err == nil {
			targetHost = h
		}
		// Redirect to HTTPS listener port if non-443
		for _, other := range lb.Listeners {
			if strings.EqualFold(other.Protocol, "HTTPS") {
				if other.Port != 443 {
					targetHost = fmt.Sprintf("%s:%d", targetHost, other.Port)
				}
				break
			}
		}
		redirURL := fmt.Sprintf("https://%s%s", targetHost, r.URL.RequestURI())
		http.Redirect(w, r, redirURL, http.StatusMovedPermanently)
		s.recordLiveMetric(lb, clientIP, r.Method, r.URL.RequestURI(), http.StatusMovedPermanently, float64(time.Since(start).Microseconds())/1000.0, 0, 0, "redirect:https")
		return
	}

	// Match L7 Policies (Name-Based HOST_HEADER and Path-Based PATH_PREFIX)
	poolID := matchL7Policy(listener, r)
	if poolID == "" {
		poolID = listener.DefaultPoolID
	}

	var targetPool *protocol.LBPool
	for _, p := range lb.Pools {
		if p.ID == poolID {
			targetPool = p
			break
		}
	}
	if targetPool == nil || len(targetPool.Members) == 0 {
		msg := fmt.Sprintf("503 Service Unavailable: no healthy upstream pool configured for %s%s", r.Host, r.URL.Path)
		http.Error(w, msg, http.StatusServiceUnavailable)
		s.recordLiveMetric(lb, clientIP, r.Method, r.URL.RequestURI(), http.StatusServiceUnavailable, float64(time.Since(start).Microseconds())/1000.0, uint64(len(r.URL.RequestURI())), uint64(len(msg)), "none")
		return
	}

	member := rp.selectMember(targetPool, clientIP)
	if member == nil {
		msg := "503 Service Unavailable: no active upstream members"
		http.Error(w, msg, http.StatusServiceUnavailable)
		s.recordLiveMetric(lb, clientIP, r.Method, r.URL.RequestURI(), http.StatusServiceUnavailable, float64(time.Since(start).Microseconds())/1000.0, uint64(len(r.URL.RequestURI())), uint64(len(msg)), targetPool.Name)
		return
	}

	connsPtr := rp.getConnCounter(member.ID)
	atomic.AddInt64(connsPtr, 1)
	defer atomic.AddInt64(connsPtr, -1)

	scheme := "http"
	if strings.EqualFold(targetPool.Protocol, "HTTPS") {
		scheme = "https"
	}
	targetURL := &url.URL{
		Scheme: scheme,
		Host:   fmt.Sprintf("%s:%d", member.IP, member.Port),
	}

	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	proxy.Transport = &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
		MaxIdleConns:          128,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}

	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origHost := req.Host
		origDirector(req)
		// Preserve client Host header so upstream virtualhosts & tests inspect routed Host cleanly
		req.Host = origHost
		req.Header.Set("X-Forwarded-Host", origHost)
		req.Header.Set("X-Forwarded-For", clientIP)
		if r.TLS != nil {
			req.Header.Set("X-Forwarded-Proto", "https")
		} else {
			req.Header.Set("X-Forwarded-Proto", "http")
		}
		req.Header.Set("X-ProCloud-Pool", targetPool.Name)
		req.Header.Set("X-ProCloud-Upstream", fmt.Sprintf("%s:%d", member.IP, member.Port))
	}

	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, err error) {
		rec.status = http.StatusBadGateway
		msg := fmt.Sprintf("502 Bad Gateway: upstream %s:%d unreachable (%v)", member.IP, member.Port, err)
		rw.WriteHeader(http.StatusBadGateway)
		_, _ = rw.Write([]byte(msg))
		rec.bytes += int64(len(msg))
	}

	w.Header().Set("X-ProCloud-LB", lb.Name)
	w.Header().Set("X-ProCloud-Pool", targetPool.Name)
	w.Header().Set("X-ProCloud-Upstream", fmt.Sprintf("%s:%d", member.IP, member.Port))

	proxy.ServeHTTP(rec, r)

	latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
	var bytesIn uint64
	if r.ContentLength > 0 {
		bytesIn = uint64(r.ContentLength)
	}
	s.recordLiveMetric(lb, clientIP, r.Method, r.URL.RequestURI(), rec.status, latencyMs, bytesIn, uint64(rec.bytes), fmt.Sprintf("%s:%d", member.IP, member.Port))
}

func matchL7Policy(l *protocol.LBListener, r *http.Request) string {
	if l == nil || len(l.Policies) == 0 {
		return ""
	}
	sorted := make([]*protocol.LBL7Policy, len(l.Policies))
	copy(sorted, l.Policies)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Priority != sorted[j].Priority {
			return sorted[i].Priority < sorted[j].Priority
		}
		return len(sorted[i].RuleValue) > len(sorted[j].RuleValue)
	})

	reqHost := strings.ToLower(strings.TrimSpace(r.Host))
	if h, _, err := net.SplitHostPort(reqHost); err == nil {
		reqHost = h
	}
	reqPath := r.URL.Path
	if reqPath == "" {
		reqPath = "/"
	}

	for _, pol := range sorted {
		val := strings.TrimSpace(pol.RuleValue)
		switch strings.ToUpper(pol.RuleType) {
		case "HOST_HEADER":
			pat := strings.ToLower(val)
			if h, _, err := net.SplitHostPort(pat); err == nil {
				pat = h
			}
			if pat == reqHost {
				return pol.TargetPoolID
			}
			if strings.HasPrefix(pat, "*.") {
				suffix := strings.TrimPrefix(pat, "*") // ".example.com"
				bare := strings.TrimPrefix(pat, "*.")  // "example.com"
				if reqHost == bare || strings.HasSuffix(reqHost, suffix) {
					return pol.TargetPoolID
				}
			}
		case "PATH_PREFIX":
			if val == "" || val == "/" {
				return pol.TargetPoolID
			}
			if !strings.HasPrefix(val, "/") {
				val = "/" + val
			}
			if strings.HasSuffix(val, "/") {
				trimmed := strings.TrimSuffix(val, "/")
				if reqPath == trimmed || strings.HasPrefix(reqPath, val) {
					return pol.TargetPoolID
				}
			} else if reqPath == val || strings.HasPrefix(reqPath, val+"/") {
				return pol.TargetPoolID
			}
		}
	}
	return ""
}

func (s *Service) serveTCPListener(ctx context.Context, lbID, listenerID string, ln net.Listener, rp *lbRuntimeProxy) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
				return
			}
		}
		go s.handleTCPConn(ctx, listenerID, rp, conn)
	}
}

func (s *Service) handleTCPConn(ctx context.Context, listenerID string, rp *lbRuntimeProxy, clientConn net.Conn) {
	defer clientConn.Close()
	start := time.Now()

	lb, _ := rp.snap.Load().(*protocol.LoadBalancer)
	if lb == nil {
		return
	}
	var listener *protocol.LBListener
	for _, l := range lb.Listeners {
		if l.ID == listenerID {
			listener = l
			break
		}
	}
	if listener == nil {
		return
	}

	var targetPool *protocol.LBPool
	for _, p := range lb.Pools {
		if p.ID == listener.DefaultPoolID {
			targetPool = p
			break
		}
	}
	clientIP := clientConn.RemoteAddr().String()
	if h, _, err := net.SplitHostPort(clientIP); err == nil {
		clientIP = h
	}

	if targetPool == nil || len(targetPool.Members) == 0 {
		s.recordLiveMetric(lb, clientIP, "TCP", listener.Name, 503, 0, 0, 0, "none")
		return
	}
	member := rp.selectMember(targetPool, clientIP)
	if member == nil {
		s.recordLiveMetric(lb, clientIP, "TCP", targetPool.Name, 503, 0, 0, 0, "none")
		return
	}

	connsPtr := rp.getConnCounter(member.ID)
	atomic.AddInt64(connsPtr, 1)
	defer atomic.AddInt64(connsPtr, -1)

	upstreamAddr := fmt.Sprintf("%s:%d", member.IP, member.Port)
	upConn, err := net.DialTimeout("tcp", upstreamAddr, 5*time.Second)
	if err != nil {
		s.recordLiveMetric(lb, clientIP, "TCP", targetPool.Name, 502, float64(time.Since(start).Microseconds())/1000.0, 0, 0, upstreamAddr)
		return
	}
	defer upConn.Close()

	var bytesIn, bytesOut int64
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		n, _ := io.Copy(upConn, clientConn)
		atomic.AddInt64(&bytesIn, n)
		if tc, ok := upConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		n, _ := io.Copy(clientConn, upConn)
		atomic.AddInt64(&bytesOut, n)
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = upConn.Close()
		<-done
	case <-done:
	}

	latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
	s.recordLiveMetric(lb, clientIP, "TCP", targetPool.Name, 200, latencyMs, uint64(atomic.LoadInt64(&bytesIn)), uint64(atomic.LoadInt64(&bytesOut)), upstreamAddr)
}

func (rp *lbRuntimeProxy) getConnCounter(memberID string) *int64 {
	if v, ok := rp.activeCon.Load(memberID); ok {
		return v.(*int64)
	}
	var c int64
	actual, _ := rp.activeCon.LoadOrStore(memberID, &c)
	return actual.(*int64)
}

func (rp *lbRuntimeProxy) selectMember(pool *protocol.LBPool, clientIP string) *protocol.LBMember {
	if pool == nil || len(pool.Members) == 0 {
		return nil
	}
	candidates := make([]*protocol.LBMember, 0, len(pool.Members))
	for _, m := range pool.Members {
		if !strings.EqualFold(m.Status, "unhealthy") {
			candidates = append(candidates, m)
		}
	}
	if len(candidates) == 0 {
		candidates = pool.Members
	}

	algo := strings.ToLower(strings.TrimSpace(pool.Algorithm))
	switch algo {
	case "ip_hash":
		h := fnv.New32a()
		_, _ = h.Write([]byte(clientIP))
		idx := int(h.Sum32()) % len(candidates)
		return candidates[idx]

	case "least_conn":
		best := candidates[0]
		bestConns := atomic.LoadInt64(rp.getConnCounter(best.ID))
		for _, m := range candidates[1:] {
			c := atomic.LoadInt64(rp.getConnCounter(m.ID))
			if c < bestConns {
				best = m
				bestConns = c
			}
		}
		return best

	default: // weighted round_robin
		var expanded []*protocol.LBMember
		for _, m := range candidates {
			w := m.Weight
			if w <= 0 {
				w = 1
			}
			if w > 16 {
				w = 16
			}
			for i := 0; i < w; i++ {
				expanded = append(expanded, m)
			}
		}
		seq := atomic.AddUint64(&rp.rrCounter, 1) - 1
		return expanded[seq%uint64(len(expanded))]
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (s *Service) recordLiveMetric(lb *protocol.LoadBalancer, clientIP, method, path string, statusCode int, latencyMs float64, bytesIn, bytesOut uint64, upstream string) {
	tracker := s.getOrCreateTracker(lb)
	now := time.Now()

	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	tracker.totalRequests++
	tracker.bytesIn += bytesIn
	tracker.bytesOut += bytesOut

	if statusCode >= 500 {
		tracker.status5xx++
		tracker.totalErrors++
	} else if statusCode >= 400 {
		tracker.status4xx++
		tracker.totalErrors++
	} else if statusCode >= 300 {
		tracker.status3xx++
	} else {
		tracker.status2xx++
	}

	if tracker.totalRequests == 1 {
		tracker.avgLatencyMs = latencyMs
		tracker.p95LatencyMs = latencyMs
	} else {
		tracker.avgLatencyMs = tracker.avgLatencyMs*0.85 + latencyMs*0.15
		if latencyMs > tracker.p95LatencyMs {
			tracker.p95LatencyMs = tracker.p95LatencyMs*0.5 + latencyMs*0.5
		}
	}

	entry := &protocol.LBLogEntry{
		Timestamp:  now,
		ClientIP:   clientIP,
		Method:     method,
		Path:       path,
		StatusCode: statusCode,
		LatencyMs:  latencyMs,
		Upstream:   upstream,
	}
	tracker.recentLogs = append([]*protocol.LBLogEntry{entry}, tracker.recentLogs...)
	if len(tracker.recentLogs) > 30 {
		tracker.recentLogs = tracker.recentLogs[:30]
	}

	elapsed := now.Sub(tracker.lastSampleTime).Seconds()
	if elapsed >= 1.0 {
		delta := tracker.totalRequests - tracker.lastRequests
		tracker.currentRPS = float64(delta) / elapsed
		tracker.lastRequests = tracker.totalRequests
		tracker.lastSampleTime = now
		tracker.history = append(tracker.history, &protocol.LBTrafficPoint{
			Timestamp: now.Unix(),
			RPS:       tracker.currentRPS,
			Errors:    tracker.totalErrors,
			LatencyMs: tracker.avgLatencyMs,
		})
		if len(tracker.history) > 20 {
			tracker.history = tracker.history[len(tracker.history)-20:]
		}
	}
}

// extractHostPort parses Podman port mappings like "8080:80", "0.0.0.0:30080->80/tcp", or "30080".
func extractHostPort(ports []string, preferredContainerPort int) (int, bool) {
	var firstValid int
	for _, raw := range ports {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		// Strip protocol suffix e.g. "/tcp"
		if idx := strings.Index(raw, "/"); idx != -1 {
			raw = raw[:idx]
		}
		var hostPart, ctrPart string
		if strings.Contains(raw, "->") {
			parts := strings.SplitN(raw, "->", 2)
			hostPart, ctrPart = parts[0], parts[1]
		} else if strings.Contains(raw, ":") {
			idx := strings.LastIndex(raw, ":")
			hostPart, ctrPart = raw[:idx], raw[idx+1:]
		} else {
			hostPart = raw
		}
		// Host part may itself be "127.0.0.1:8080"
		if idx := strings.LastIndex(hostPart, ":"); idx != -1 {
			hostPart = hostPart[idx+1:]
		}
		hp, herr := strconv.Atoi(strings.TrimSpace(hostPart))
		if herr != nil || hp <= 0 || hp > 65535 {
			continue
		}
		if firstValid == 0 {
			firstValid = hp
		}
		if preferredContainerPort > 0 {
			if cp, cerr := strconv.Atoi(strings.TrimSpace(ctrPart)); cerr == nil && cp == preferredContainerPort {
				return hp, true
			}
			if hp == preferredContainerPort {
				return hp, true
			}
		}
	}
	if firstValid > 0 {
		return firstValid, true
	}
	return 0, false
}

// resolveEndpointForTarget resolves both IP and optional default/NodePort port for container, pod, database, and nodeport targets.
func (s *Service) resolveEndpointForTarget(ctx context.Context, targetType, targetRef string, requestedPort int) (string, int, error) {
	tt := strings.ToLower(strings.TrimSpace(targetType))
	switch tt {
	case "nodeport":
		// Format options:
		// 1. targetRef = "container:<name>" / "pod:<name>" or bare container/pod name -> resolve published hostPort on 127.0.0.1
		// 2. targetRef = "127.0.0.1:30080" or "30080" -> parse port directly
		ref := strings.TrimSpace(targetRef)
		if host, pStr, err := net.SplitHostPort(ref); err == nil {
			if p, perr := strconv.Atoi(pStr); perr == nil && p > 0 {
				if host == "" {
					host = "127.0.0.1"
				}
				return host, p, nil
			}
		}
		if p, err := strconv.Atoi(ref); err == nil && p > 0 && p <= 65535 {
			return "127.0.0.1", p, nil
		}
		if s.runtime != nil && ref != "" {
			if ctr, err := s.runtime.InspectContainer(ctx, strings.TrimPrefix(ref, "container:")); err == nil && ctr != nil {
				if hp, ok := extractHostPort(ctr.Ports, requestedPort); ok {
					return "127.0.0.1", hp, nil
				}
			}
			if pod, err := s.runtime.InspectPod(ctx, strings.TrimPrefix(ref, "pod:")); err == nil && pod != nil {
				if hp, ok := extractHostPort(pod.Ports, requestedPort); ok {
					return "127.0.0.1", hp, nil
				}
				for _, c := range pod.Containers {
					if hp, ok := extractHostPort(c.Ports, requestedPort); ok {
						return "127.0.0.1", hp, nil
					}
				}
			}
		}
		if requestedPort > 0 && requestedPort <= 65535 {
			return "127.0.0.1", requestedPort, nil
		}
		return "", 0, fmt.Errorf("unable to resolve nodeport for %q", targetRef)

	case "database", "db", "dbaas":
		if s.dbaasSvc != nil && targetRef != "" {
			cluster, err := s.dbaasSvc.GetCluster(ctx, targetRef)
			if err != nil {
				if clusters, lerr := s.dbaasSvc.ListClusters(ctx, ""); lerr == nil {
					for _, c := range clusters {
						if strings.EqualFold(c.Name, targetRef) || c.ID == targetRef {
							cluster = c
							break
						}
						for _, n := range c.Nodes {
							if strings.EqualFold(n.Name, targetRef) || n.ID == targetRef {
								ip := "127.0.0.1"
								p := n.Port
								if requestedPort > 0 {
									p = requestedPort
								}
								if p <= 0 {
									p = c.Port
								}
								return ip, p, nil
							}
						}
					}
				}
			}
			if cluster != nil {
				var primary *protocol.DBNode
				for _, n := range cluster.Nodes {
					if n.Role == "primary" {
						primary = n
						break
					}
				}
				if primary == nil && len(cluster.Nodes) > 0 {
					primary = cluster.Nodes[0]
				}
				p := requestedPort
				if p <= 0 {
					if primary != nil && primary.Port > 0 {
						p = primary.Port
					} else {
						p = cluster.Port
					}
				}
				// Prefer host-forwarded 127.0.0.1:<nodePort> when published locally, otherwise primary InternalIP
				if primary != nil && primary.Port > 0 && (requestedPort <= 0 || requestedPort == primary.Port || primary.InternalIP == "") {
					return "127.0.0.1", p, nil
				}
				if primary != nil && primary.InternalIP != "" {
					return primary.InternalIP, p, nil
				}
				return "127.0.0.1", p, nil
			}
		}
		if s.runtime != nil && targetRef != "" {
			if ctr, err := s.runtime.InspectContainer(ctx, targetRef); err == nil && ctr != nil {
				if hp, ok := extractHostPort(ctr.Ports, requestedPort); ok {
					return "127.0.0.1", hp, nil
				}
				if ctr.IPAddress != "" {
					return ctr.IPAddress, requestedPort, nil
				}
			}
		}
		if requestedPort > 0 {
			return "127.0.0.1", requestedPort, nil
		}
		return "", 0, fmt.Errorf("unable to resolve database target %q", targetRef)

	case "container":
		if s.runtime == nil {
			return "", requestedPort, fmt.Errorf("runtime not configured")
		}
		ctr, err := s.runtime.InspectContainer(ctx, targetRef)
		if err != nil {
			return "", requestedPort, err
		}
		if ctr != nil {
			// If published NodePort exists matching requestedPort (or container has no direct IP on macOS), resolve 127.0.0.1
			if hp, ok := extractHostPort(ctr.Ports, requestedPort); ok && (requestedPort <= 0 || ctr.IPAddress == "" || hp == requestedPort) {
				p := requestedPort
				if p <= 0 {
					p = hp
				}
				return "127.0.0.1", p, nil
			}
			if ctr.IPAddress != "" {
				return ctr.IPAddress, requestedPort, nil
			}
		}

	case "pod":
		if s.runtime == nil {
			return "", requestedPort, fmt.Errorf("runtime not configured")
		}
		pod, err := s.runtime.InspectPod(ctx, targetRef)
		if err != nil {
			return "", requestedPort, err
		}
		if pod != nil {
			if hp, ok := extractHostPort(pod.Ports, requestedPort); ok && (requestedPort <= 0 || hp == requestedPort) {
				p := requestedPort
				if p <= 0 {
					p = hp
				}
				return "127.0.0.1", p, nil
			}
			for _, c := range pod.Containers {
				ctrRef := c.ID
				if len(c.Names) > 0 {
					ctrRef = c.Names[0]
				}
				if ctr, err := s.runtime.InspectContainer(ctx, ctrRef); err == nil && ctr != nil {
					if hp, ok := extractHostPort(ctr.Ports, requestedPort); ok && (requestedPort <= 0 || ctr.IPAddress == "" || hp == requestedPort) {
						p := requestedPort
						if p <= 0 {
							p = hp
						}
						return "127.0.0.1", p, nil
					}
					if ctr.IPAddress != "" {
						return ctr.IPAddress, requestedPort, nil
					}
				}
			}
		}
	}
	return "", requestedPort, fmt.Errorf("unable to resolve endpoint for %s/%s", targetType, targetRef)
}
