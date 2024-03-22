package main

import (
	"bytes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/tjfoc/gmsm/sm4"
	"io/ioutil"
	"log"
	"net/http"
	"net/url"
	"strings"
)

type Proxy struct {
	block   cipher.Block
	address string
	sm4Key  []byte
	dataKey string
}

func main() {
	var (
		port       string
		sm4KeyStr  string
		targetAddr string
		dataKey    string
	)

	// 定义标志和默认值
	flag.StringVar(&port, "port", "18090", "代理服务器监听的端口")
	flag.StringVar(&sm4KeyStr, "sm4key", "1809012345678910", "SM4密钥")
	flag.StringVar(&targetAddr, "target", "127.0.0.1:80", "目标服务器地址")
	flag.StringVar(&dataKey, "datakey", "data", "数据键名")

	// 解析命令行参数
	flag.Parse()

	// 校验和修正目标地址格式
	if !strings.Contains(targetAddr, ":") && len(targetAddr) < 5 {
		targetAddr = "127.0.0.1:" + targetAddr
	}
	if !strings.HasPrefix(targetAddr, "http") {
		targetAddr = "http://" + targetAddr
	}

	// 校验URL合法性（可选）
	u, err := url.Parse(targetAddr)
	if err != nil {
		fmt.Println("无效的目标地址:", err)
		return
	}
	// 现在你可以安全地使用这些参数了
	fmt.Printf("监听端口: %s\n", port)
	fmt.Printf("SM4密钥: %s\n", sm4KeyStr)
	fmt.Printf("目标地址: %s\n", u.String())
	fmt.Printf("数据键名: %s\n", dataKey)

	block, err := sm4.NewCipher([]byte(sm4KeyStr))
	if err != nil {
		fmt.Println("无效的SM4密钥:", err)
		log.Fatal(err)
		return
	}
	proxy := &Proxy{block: block, sm4Key: []byte(sm4KeyStr), address: targetAddr, dataKey: dataKey}

	http.HandleFunc("/", proxy.handleRequest)
	err = http.ListenAndServe(":"+port, nil)
	if err != nil {
		fmt.Println("启动服务失败:", err)
		log.Fatal(err)
	}
}

func (p *Proxy) handleRequest(w http.ResponseWriter, r *http.Request) {
	var encryptedPayload []byte
	var err error

	switch r.Method {
	case http.MethodGet, http.MethodDelete:
		encryptedPayload, err = getQueryParamAsHex(r, p.dataKey)
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		encryptedPayload, err = readRequestBody(r, p.dataKey)
	default:
		http.Error(w, "Unsupported method", http.StatusMethodNotAllowed)
		return
	}
	log.Printf("encryptedPayload: %q", encryptedPayload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	plaintext, err := p.decrypt(encryptedPayload)
	log.Printf("plaintext: %q", plaintext)
	if err != nil {
		http.Error(w, "Failed to decrypt request", http.StatusInternalServerError)
		return
	}

	if r.Method == http.MethodGet {
		updateQueryParams(p, r, string(plaintext))
	} else {
		r.ContentLength = int64(len(plaintext))
		r.Body = ioutil.NopCloser(bytes.NewReader(plaintext))
	}

	urlStr := p.address + r.URL.String()
	fmt.Printf("Forward Request URL: %q\n", urlStr)
	targetURL, err := url.Parse(urlStr)
	if err != nil {
		http.Error(w, "Failed to parse target URL", http.StatusBadRequest)
		return
	}
	log.Printf("Before forwarding request: Target URL: %s", targetURL.String())
	log.Printf("Headers: %+v", r.Header)
	var resp *http.Response
	if r.Method == http.MethodGet {
		resp, err = http.Get(urlStr)
		if err != nil {
			log.Fatal(err)
		}
	} else {
		jsonData, err := json.Marshal(plaintext)
		if err != nil {
			fmt.Println("Error encoding JSON:", err)
			return
		}
		resp, err = http.Post(urlStr, "application/json", bytes.NewBuffer(jsonData))
		if err != nil {
			log.Printf("Error occurred while forwarding the request: %v", err)
			http.Error(w, "Failed to forward the request", http.StatusInternalServerError)
		}
	}
	defer resp.Body.Close()
	log.Printf("After forwarding request: Response Status Code: %d", resp.StatusCode)

	rawResponseBody, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "Failed to read response body", http.StatusInternalServerError)
		return
	}
	log.Printf("After forwarding request: rawResponseBody: %q", rawResponseBody)

	encryptedResponseBody, err := p.encrypt(rawResponseBody)
	if err != nil {
		http.Error(w, "Failed to encrypt response", http.StatusInternalServerError)
		return
	}
	encryptedPayload = []byte(hex.EncodeToString(encryptedResponseBody))
	// 打印加密后的响应内容（可选，取决于需求）
	fmt.Printf("Encrypted Response Body: %s\n", string(encryptedPayload))

	// 返回加密后的响应
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(encryptedPayload)
}

func getQueryParamAsHex(r *http.Request, paramName string) ([]byte, error) {
	values := r.URL.Query()
	val, ok := values[paramName]
	if !ok || len(val) == 0 {
		return nil, fmt.Errorf("Missing '%s' parameter in GET request", paramName)
	}
	return hex.DecodeString(val[0])
}

func readRequestBody(r *http.Request, paramName string) ([]byte, error) {
	body, err := ioutil.ReadAll(r.Body)
	if err != nil || string(body) == "" {
		return nil, fmt.Errorf("Missing '%s' body in POST request", paramName)
	}
	var jsonData map[string]interface{}
	// 解析JSON数据
	err = json.Unmarshal(body, &jsonData)
	if err != nil || jsonData == nil || jsonData[paramName] == nil {
		fmt.Println("Error decoding JSON:", err)
		return nil, fmt.Errorf("Missing '%s' body in POST request", paramName)
	}
	result := jsonData[paramName].(string)
	// 检查键名
	if result == "" {
		fmt.Println("Error decoding JSON:", err)
		return nil, fmt.Errorf("Missing '%s' body in POST request", paramName)
	}
	return hex.DecodeString(result)
}

func updateQueryParams(p *Proxy, r *http.Request, newQueryParams string) {
	query, err := url.ParseQuery(newQueryParams)
	if err != nil {
		http.Error(r.Context().Value(http.LocalAddrContextKey).(http.ResponseWriter), "Failed to parse new query parameters", http.StatusBadRequest)
		return
	}
	r.URL.RawQuery = mergeQueryParams(p, r.URL.Query(), query).Encode()
}

func mergeQueryParams(p *Proxy, currentQuery url.Values, newQuery url.Values) url.Values {
	currentQuery.Del(p.dataKey)
	for k, v := range newQuery {
		currentQuery[k] = append(currentQuery[k], v...)
	}
	return currentQuery
}

func (p *Proxy) encrypt(plaintext []byte) ([]byte, error) {
	block, err := sm4.NewCipher(p.sm4Key)
	if err != nil {
		return nil, err
	}

	// 填充
	plaintext = pkcs5Pad(plaintext, block.BlockSize())

	ciphertext := make([]byte, len(plaintext))
	for i := 0; i < len(plaintext); i += block.BlockSize() {
		block.Encrypt(ciphertext[i:], plaintext[i:])
	}

	return ciphertext, nil
}

func (p *Proxy) decrypt(ciphertext []byte) ([]byte, error) {
	block, err := sm4.NewCipher(p.sm4Key)
	if err != nil {
		return nil, err
	}

	if len(ciphertext)%block.BlockSize() != 0 {
		return nil, errors.New("ciphertext is not a multiple of the block size")
	}

	plaintext := make([]byte, len(ciphertext))
	for i := 0; i < len(ciphertext); i += block.BlockSize() {
		block.Decrypt(plaintext[i:], ciphertext[i:])
	}

	// 去除填充
	plaintext = pkcs5Unpad(plaintext)

	return plaintext, nil
}

// PKCS#5填充
func pkcs5Pad(src []byte, blockSize int) []byte {
	padLen := blockSize - len(src)%blockSize
	padText := bytes.Repeat([]byte{byte(padLen)}, padLen)
	return append(src, padText...)
}

func pkcs5Unpad(src []byte) []byte {
	length := len(src)
	unpadLen := int(src[length-1])
	return src[:(length - unpadLen)]
}
