package main

import (
	"bytes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/tjfoc/gmsm/sm4"
)

// ============================================================================
// 限流器（滑动窗口，按 URL 路径分别限流）
// ============================================================================

// RateLimiter 滑动窗口限流器
type RateLimiter struct {
	windowSize  time.Duration
	maxRequests int
	requests    []time.Time
	mu          sync.Mutex
}

// NewRateLimiter 创建新的限流器
func NewRateLimiter(windowSize time.Duration, maxRequests int) *RateLimiter {
	return &RateLimiter{
		windowSize:  windowSize,
		maxRequests: maxRequests,
		requests:    make([]time.Time, 0, maxRequests),
	}
}

// Allow 检查是否允许当前请求通过
func (rl *RateLimiter) Allow() bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	windowStart := now.Add(-rl.windowSize)

	// 清理过期请求记录
	valid := rl.requests[:0]
	for _, t := range rl.requests {
		if t.After(windowStart) {
			valid = append(valid, t)
		}
	}
	rl.requests = valid

	if len(rl.requests) >= rl.maxRequests {
		return false
	}
	rl.requests = append(rl.requests, now)
	return true
}

// GetStats 获取当前窗口内的请求数与最大值
func (rl *RateLimiter) GetStats() (int, int) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	windowStart := now.Add(-rl.windowSize)
	current := 0
	for _, t := range rl.requests {
		if t.After(windowStart) {
			current++
		}
	}
	return current, rl.maxRequests
}

// URLRateLimiter 按 URL 路径分别限流的管理器
type URLRateLimiter struct {
	limiters    map[string]*RateLimiter
	windowSize  time.Duration
	maxRequests int
	mu          sync.RWMutex
}

// NewURLRateLimiter 创建 URL 级限流管理器
func NewURLRateLimiter(windowSize time.Duration, maxRequests int) *URLRateLimiter {
	return &URLRateLimiter{
		limiters:    make(map[string]*RateLimiter),
		windowSize:  windowSize,
		maxRequests: maxRequests,
	}
}

// Allow 检查指定路径是否允许通过
func (u *URLRateLimiter) Allow(path string) bool {
	return u.getOrCreate(path).Allow()
}

// GetStats 获取指定路径的限流统计
func (u *URLRateLimiter) GetStats(path string) (int, int) {
	return u.getOrCreate(path).GetStats()
}

// GetAllStats 获取所有路径的限流快照
func (u *URLRateLimiter) GetAllStats() map[string]map[string]interface{} {
	u.mu.RLock()
	defer u.mu.RUnlock()

	stats := make(map[string]map[string]interface{}, len(u.limiters))
	for path, l := range u.limiters {
		cur, max := l.GetStats()
		stats[path] = map[string]interface{}{
			"current_requests": cur,
			"max_requests":     max,
			"remaining":        max - cur,
			"window_size":      u.windowSize.Seconds(),
		}
	}
	return stats
}

// getOrCreate 获取或创建指定路径对应的限流器
func (u *URLRateLimiter) getOrCreate(path string) *RateLimiter {
	u.mu.RLock()
	if l, ok := u.limiters[path]; ok {
		u.mu.RUnlock()
		return l
	}
	u.mu.RUnlock()

	u.mu.Lock()
	defer u.mu.Unlock()
	if l, ok := u.limiters[path]; ok {
		return l
	}
	l := NewRateLimiter(u.windowSize, u.maxRequests)
	u.limiters[path] = l
	return l
}

// ============================================================================
// 代理核心
// ============================================================================

// Proxy 代理服务结构体
type Proxy struct {
	requestBlock   cipher.Block    // 请求解密 SM4 Cipher
	responseBlock  cipher.Block    // 响应加密 SM4 Cipher
	address        string          // 目标服务器地址（含 scheme）
	dataKey        string          // 加密载荷的字段名
	skipPrefixes   []string        // 跳过加解密的路径前缀
	client         *http.Client    // 转发 HTTP 客户端
	urlRateLimiter *URLRateLimiter // URL 级限流器
}

func main() {
	var (
		port           string
		requestKeyStr  string
		responseKeyStr string
		targetAddr     string
		dataKey        string
		timeout        int
		rateLimit      string
		skipPaths      string
	)

	flag.StringVar(&port, "port", "18090", "代理服务器监听端口")
	flag.StringVar(&requestKeyStr, "request-key", "1809012345678910", "请求解密SM4密钥（16字节）")
	flag.StringVar(&responseKeyStr, "response-key", "1809012345678910", "响应加密SM4密钥（16字节）")
	flag.StringVar(&targetAddr, "target", "127.0.0.1:81", "目标服务器地址")
	flag.StringVar(&dataKey, "data-key", "data", "加密载荷字段名")
	flag.IntVar(&timeout, "timeout", 30, "HTTP请求超时时间(秒)")
	flag.StringVar(&rateLimit, "rate-limit", "60,60", "限流配置，格式：窗口秒数,最大请求数，如 60,10")
	flag.StringVar(&skipPaths, "skip-paths", "/upload,/download,/file,/static",
		"跳过加解密的路径前缀，多个用逗号分隔；命中则透明转发（用于文件上传/下载）")

	flag.Parse()

	if len(requestKeyStr) != 16 {
		log.Fatal("请求解密密钥长度必须为16字节")
	}
	if len(responseKeyStr) != 16 {
		log.Fatal("响应加密密钥长度必须为16字节")
	}

	targetAddr = normalizeTargetAddress(targetAddr)
	u, err := url.Parse(targetAddr)
	if err != nil {
		log.Fatal("无效的目标地址:", err)
	}

	requestBlock, err := sm4.NewCipher([]byte(requestKeyStr))
	if err != nil {
		log.Fatal("无效的请求解密密钥:", err)
	}
	responseBlock, err := sm4.NewCipher([]byte(responseKeyStr))
	if err != nil {
		log.Fatal("无效的响应加密密钥:", err)
	}

	client := &http.Client{
		Timeout: time.Duration(timeout) * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	urlRateLimiter := buildRateLimiter(rateLimit)

	proxy := &Proxy{
		requestBlock:   requestBlock,
		responseBlock:  responseBlock,
		address:        targetAddr,
		dataKey:        dataKey,
		skipPrefixes:   parseSkipPaths(skipPaths),
		client:         client,
		urlRateLimiter: urlRateLimiter,
	}

	log.Printf("监听端口: %s", port)
	log.Printf("请求解密密钥: %s", requestKeyStr)
	log.Printf("响应加密密钥: %s", responseKeyStr)
	log.Printf("目标地址: %s", u.String())
	log.Printf("数据键名: %s", dataKey)
	log.Printf("超时时间: %d秒", timeout)
	log.Printf("跳过加解密路径前缀: %v", proxy.skipPrefixes)

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      http.HandlerFunc(proxy.handleRequest),
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	log.Printf("代理服务器启动在端口 %s", port)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal("启动服务失败:", err)
	}
}

// buildRateLimiter 根据命令行参数构建 URL 级限流器
func buildRateLimiter(rateLimit string) *URLRateLimiter {
	if rateLimit == "" {
		log.Printf("使用默认URL限流配置：每个路径60秒内最多60次请求")
		return NewURLRateLimiter(60*time.Second, 60)
	}
	parts := strings.Split(rateLimit, ",")
	if len(parts) != 2 {
		log.Fatal("限流配置格式错误，应为：窗口秒数,最大请求数，如 60,10")
	}
	var windowSeconds, maxRequests int
	if _, err := fmt.Sscanf(parts[0], "%d", &windowSeconds); err != nil || windowSeconds <= 0 {
		log.Fatal("时间窗口秒数必须是正整数")
	}
	if _, err := fmt.Sscanf(parts[1], "%d", &maxRequests); err != nil || maxRequests <= 0 {
		log.Fatal("最大请求数必须是正整数")
	}
	log.Printf("URL限流配置：每个路径%d秒内最多%d次请求", windowSeconds, maxRequests)
	return NewURLRateLimiter(time.Duration(windowSeconds)*time.Second, maxRequests)
}

// parseSkipPaths 解析跳过加解密的路径前缀列表，去除空值与首尾空白
func parseSkipPaths(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// normalizeTargetAddress 标准化目标地址：补全 scheme，补全本地地址
func normalizeTargetAddress(targetAddr string) string {
	if !strings.Contains(targetAddr, ":") && len(targetAddr) < 5 {
		targetAddr = "127.0.0.1:" + targetAddr
	}
	if !strings.HasPrefix(targetAddr, "http") {
		targetAddr = "http://" + targetAddr
	}
	return targetAddr
}

// ============================================================================
// 请求入口分发
// ============================================================================

// handleRequest 代理入口：统计接口 / 透明转发 / 加解密代理分发
func (p *Proxy) handleRequest(w http.ResponseWriter, r *http.Request) {
	requestID := fmt.Sprintf("%d", time.Now().UnixNano())
	log.Printf("[%s] 收到请求: %s %s", requestID, r.Method, r.URL.Path)

	if r.URL.Path == "/_stats" {
		p.handleStats(w, r)
		return
	}
	if r.URL.Path == "/_ping" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		return
	}

	if !p.urlRateLimiter.Allow(r.URL.Path) {
		current, max := p.urlRateLimiter.GetStats(r.URL.Path)
		log.Printf("[%s] 请求被限流，路径: %s, 当前窗口内请求数: %d/%d", requestID, r.URL.Path, current, max)
		w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", max))
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(p.urlRateLimiter.windowSize).Unix()))
		http.Error(w, "请求过于频繁，请稍后再试", http.StatusTooManyRequests)
		return
	}

	w.Header().Set("X-Request-ID", requestID)
	w.Header().Set("X-Proxy-Server", "SM4-Proxy")
	current, max := p.urlRateLimiter.GetStats(r.URL.Path)
	w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", max))
	w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", max-current))

	// 命中跳过规则：透明转发（文件上传/下载等）
	if p.shouldSkip(r) {
		log.Printf("[%s] 命中跳过规则，透明转发: %s", requestID, r.URL.Path)
		p.passthrough(w, r, requestID)
		return
	}

	p.handleEncryptedRequest(w, r, requestID)
}

// shouldSkip 判断本次请求是否应跳过加解密
// 规则：路径前缀命中 OR multipart 请求（文件上传）
func (p *Proxy) shouldSkip(r *http.Request) bool {
	path := r.URL.Path
	for _, prefix := range p.skipPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(strings.ToLower(ct), "multipart/") {
		return true
	}
	return false
}

// ============================================================================
// 透明转发（不加解密）
// ============================================================================

// passthrough 将请求原封不动转发至目标服务器，响应以流方式回传
// 用途：文件上传、文件下载、二进制流、静态资源
func (p *Proxy) passthrough(w http.ResponseWriter, r *http.Request, requestID string) {
	targetURL := p.address + r.URL.Path
	if r.URL.RawQuery != "" {
		targetURL += "?" + r.URL.RawQuery
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, r.Body)
	if err != nil {
		log.Printf("[%s] 构造透传请求失败: %v", requestID, err)
		http.Error(w, "构造透传请求失败", http.StatusInternalServerError)
		return
	}
	copyRequestHeader(req, r)
	if r.ContentLength > 0 {
		req.ContentLength = r.ContentLength
	}

	log.Printf("[%s] 透明转发到: %s", requestID, req.URL.String())

	resp, err := p.client.Do(req)
	if err != nil {
		log.Printf("[%s] 透传请求失败: %v", requestID, err)
		http.Error(w, "转发请求失败", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		log.Printf("[%s] 透传响应写回失败: %v", requestID, err)
	}
	log.Printf("[%s] 透传完成，状态码: %d", requestID, resp.StatusCode)
}

// ============================================================================
// 加解密代理
// ============================================================================

// handleEncryptedRequest 处理需要加解密的普通接口请求
// 前端约定：
//   - GET/DELETE: URL query 携带 ?data=<sm4_hex>
//   - POST/PUT/PATCH: body 为 {"data":"<sm4_hex>"}
//
// 加密明文：统一为 JSON 对象（业务参数）
// 响应：目标返回的原始响应体（任意文本/JSON）整体加密后以 {"data":"<hex>"} 返回
func (p *Proxy) handleEncryptedRequest(w http.ResponseWriter, r *http.Request, requestID string) {
	switch r.Method {
	case http.MethodGet, http.MethodDelete, http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		http.Error(w, "不支持的方法", http.StatusMethodNotAllowed)
		return
	}

	encryptedPayload, err := p.extractEncryptedPayload(r)
	if err != nil {
		log.Printf("[%s] 解析请求失败: %v", requestID, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	plaintext, err := p.decrypt(encryptedPayload)
	if err != nil {
		log.Printf("[%s] 解密失败: %v", requestID, err)
		http.Error(w, "解密失败", http.StatusBadRequest)
		return
	}
	log.Printf("[%s] 解密后明文: %s", requestID, string(plaintext))

	resp, err := p.forwardRequest(r, plaintext, requestID)
	if err != nil {
		log.Printf("[%s] 转发请求失败: %v", requestID, err)
		http.Error(w, "转发请求失败", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// 响应端二次判断：若目标返回的不是文本/JSON（例如文件流），直接透传
	if !isTextualResponse(resp.Header.Get("Content-Type")) {
		log.Printf("[%s] 目标响应为非文本类型(%s)，直接透传",
			requestID, resp.Header.Get("Content-Type"))
		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, resp.Body); err != nil {
			log.Printf("[%s] 响应写回失败: %v", requestID, err)
		}
		return
	}

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("[%s] 读取响应失败: %v", requestID, err)
		http.Error(w, "读取响应失败", http.StatusInternalServerError)
		return
	}

	encryptedBody, err := p.encrypt(rawBody)
	if err != nil {
		log.Printf("[%s] 加密响应失败: %v", requestID, err)
		http.Error(w, "加密响应失败", http.StatusInternalServerError)
		return
	}

	respJSON, err := json.Marshal(map[string]string{
		p.dataKey: hex.EncodeToString(encryptedBody),
	})
	if err != nil {
		log.Printf("[%s] JSON序列化失败: %v", requestID, err)
		http.Error(w, "JSON序列化失败", http.StatusInternalServerError)
		return
	}

	// 复制除 Content-Type / Content-Length 外的响应头
	for k, vs := range resp.Header {
		if strings.EqualFold(k, "Content-Type") || strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	if _, err := w.Write(respJSON); err != nil {
		log.Printf("[%s] 写入响应失败: %v", requestID, err)
	}
	log.Printf("[%s] 请求处理完成，状态码: %d", requestID, resp.StatusCode)
}

// extractEncryptedPayload 从请求中提取加密载荷（hex 字节）
// 优先级：URL query 的 dataKey > body JSON 中的 dataKey 字段
func (p *Proxy) extractEncryptedPayload(r *http.Request) ([]byte, error) {
	if v := r.URL.Query().Get(p.dataKey); v != "" {
		return decodeHex(v)
	}

	if r.Body == nil {
		return nil, fmt.Errorf("请求中缺少'%s'参数", p.dataKey)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("读取请求体失败: %v", err)
	}
	_ = r.Body.Close()
	if len(body) == 0 {
		return nil, fmt.Errorf("请求中缺少'%s'参数", p.dataKey)
	}

	var m map[string]interface{}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("解析JSON失败: %v", err)
	}
	v, ok := m[p.dataKey]
	if !ok {
		return nil, fmt.Errorf("JSON中缺少'%s'字段", p.dataKey)
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return nil, fmt.Errorf("'%s'字段必须为非空字符串", p.dataKey)
	}
	return decodeHex(s)
}

// decodeHex 校验并解码 hex 字符串
func decodeHex(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("无效的hex字符串长度")
	}
	return hex.DecodeString(s)
}

// forwardRequest 将解密后的明文组装并转发到目标服务器
//   - GET/DELETE：明文视为 JSON 或 query 字符串，展平为 query 参数
//   - POST/PUT/PATCH：明文作为 JSON body 原样转发
func (p *Proxy) forwardRequest(r *http.Request, plaintext []byte, requestID string) (*http.Response, error) {
	parsedURL, err := url.Parse(p.address + r.URL.Path)
	if err != nil {
		return nil, fmt.Errorf("解析目标URL失败: %v", err)
	}

	// 剔除原始 query 中的 dataKey，避免泄漏加密字段
	origQuery := r.URL.Query()
	origQuery.Del(p.dataKey)

	var req *http.Request
	switch r.Method {
	case http.MethodGet, http.MethodDelete:
		q, err := p.parseDecryptedData(plaintext)
		if err != nil {
			return nil, fmt.Errorf("解析解密数据失败: %v", err)
		}
		for key, vs := range q {
			if key == p.dataKey {
				continue
			}
			origQuery[key] = append(origQuery[key], vs...)
		}
		parsedURL.RawQuery = origQuery.Encode()
		req, err = http.NewRequestWithContext(r.Context(), r.Method, parsedURL.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("创建请求失败: %v", err)
		}
	default:
		parsedURL.RawQuery = origQuery.Encode()
		req, err = http.NewRequestWithContext(r.Context(), r.Method, parsedURL.String(), bytes.NewReader(plaintext))
		if err != nil {
			return nil, fmt.Errorf("创建请求失败: %v", err)
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.ContentLength = int64(len(plaintext))
	}

	copyRequestHeader(req, r)
	// 上面已显式设置过 Content-Type/Length，需在 copy 之后再次确认
	if r.Method != http.MethodGet && r.Method != http.MethodDelete {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.ContentLength = int64(len(plaintext))
	}

	log.Printf("[%s] 转发请求到: %s", requestID, req.URL.String())
	return p.client.Do(req)
}

// parseDecryptedData 智能解析解密后的明文为 url.Values
// 支持 JSON 对象 或 key1=v1&key2=v2 格式
func (p *Proxy) parseDecryptedData(plaintext []byte) (url.Values, error) {
	s := strings.TrimSpace(string(plaintext))
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(s), &m); err == nil {
			q := make(url.Values, len(m))
			for k, v := range m {
				q.Set(k, stringifyValue(v))
			}
			return q, nil
		}
	}
	return url.ParseQuery(s)
}

// stringifyValue 将任意 JSON 值转为字符串（用于组装 query string）
func stringifyValue(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		// 整型判断
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%v", x)
	case bool:
		return fmt.Sprintf("%t", x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// copyRequestHeader 复制原请求头到新请求，跳过与链路/长度相关的头
func copyRequestHeader(dst *http.Request, src *http.Request) {
	for k, vs := range src.Header {
		if strings.EqualFold(k, "Host") ||
			strings.EqualFold(k, "Content-Length") ||
			strings.EqualFold(k, "Connection") {
			continue
		}
		for _, v := range vs {
			dst.Header.Add(k, v)
		}
	}
}

// isTextualResponse 判断响应 Content-Type 是否属于可加密的文本类型
// application/json、text/*、application/xml、application/javascript 视为文本
func isTextualResponse(contentType string) bool {
	if contentType == "" {
		return true
	}
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "text/") {
		return true
	}
	textualSubstrings := []string{
		"application/json",
		"application/xml",
		"application/javascript",
		"application/x-www-form-urlencoded",
		"+json",
		"+xml",
	}
	for _, s := range textualSubstrings {
		if strings.Contains(ct, s) {
			return true
		}
	}
	return false
}

// ============================================================================
// SM4 加解密（ECB + PKCS#5）
// ============================================================================

// encrypt 使用响应密钥加密明文（ECB/PKCS#5）
func (p *Proxy) encrypt(plaintext []byte) ([]byte, error) {
	padded := pkcs5Pad(plaintext, p.responseBlock.BlockSize())
	ciphertext := make([]byte, len(padded))
	bs := p.responseBlock.BlockSize()
	for i := 0; i < len(padded); i += bs {
		p.responseBlock.Encrypt(ciphertext[i:], padded[i:])
	}
	return ciphertext, nil
}

// decrypt 使用请求密钥解密密文（ECB/PKCS#5）
func (p *Proxy) decrypt(ciphertext []byte) ([]byte, error) {
	bs := p.requestBlock.BlockSize()
	if len(ciphertext)%bs != 0 {
		return nil, errors.New("密文长度不是块大小的倍数")
	}
	plaintext := make([]byte, len(ciphertext))
	for i := 0; i < len(ciphertext); i += bs {
		p.requestBlock.Decrypt(plaintext[i:], ciphertext[i:])
	}
	unpadded, err := pkcs5Unpad(plaintext)
	if err != nil {
		return nil, fmt.Errorf("去除填充失败: %v", err)
	}
	return unpadded, nil
}

// pkcs5Pad PKCS#5/PKCS#7 填充
func pkcs5Pad(src []byte, blockSize int) []byte {
	padLen := blockSize - len(src)%blockSize
	return append(src, bytes.Repeat([]byte{byte(padLen)}, padLen)...)
}

// pkcs5Unpad 校验并移除 PKCS#5 填充
func pkcs5Unpad(src []byte) ([]byte, error) {
	if len(src) == 0 {
		return nil, errors.New("输入数据为空")
	}
	padLen := int(src[len(src)-1])
	if padLen == 0 || padLen > len(src) {
		return nil, errors.New("无效的填充长度")
	}
	for i := len(src) - padLen; i < len(src); i++ {
		if src[i] != byte(padLen) {
			return nil, errors.New("填充验证失败")
		}
	}
	return src[:len(src)-padLen], nil
}

// ============================================================================
// 统计接口
// ============================================================================

// handleStats 返回所有 URL 路径的限流统计信息
func (p *Proxy) handleStats(w http.ResponseWriter, r *http.Request) {
	stats := map[string]interface{}{
		"url_stats":   p.urlRateLimiter.GetAllStats(),
		"total_urls":  len(p.urlRateLimiter.GetAllStats()),
		"window_size": p.urlRateLimiter.windowSize.Seconds(),
		"timestamp":   time.Now().Unix(),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stats)
}
