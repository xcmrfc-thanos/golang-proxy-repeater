/**
 * SM4 代理 - axios 通用调用封装示例
 * ------------------------------------------------------------
 * 依赖：
 *   npm i axios sm-crypto
 *
 * 约定（与代理一致）：
 *   - 加密算法：SM4 / ECB / PKCS#5，输出 hex
 *   - 请求：GET/DELETE 用 query ?data=<hex>；POST/PUT/PATCH 用 body {"data":"<hex>"}
 *   - 响应：{"data":"<hex>"}，解密后是目标服务器原始响应体（JSON 字符串）
 *   - 文件上传/下载：路径命中 --skip-paths 或 multipart 请求时，走透明转发，无需加解密
 */

import axios from 'axios';
import { sm4 } from 'sm-crypto';

// ============ 配置（按项目实际情况修改） ============
const PROXY_BASE_URL = 'http://localhost:18090';
const REQUEST_KEY = '1809012345678910'; // 请求加密密钥（16 字节）
const RESPONSE_KEY = '1809012345678910'; // 响应解密密钥（16 字节）
const DATA_KEY = 'data';

// 文件上传/下载跳过加解密的路径前缀（需与后端 --skip-paths 保持一致）
const SKIP_PREFIXES = ['/upload', '/download', '/file', '/static'];

// ============ SM4 工具 ============

/**
 * encrypt 使用请求密钥对字符串加密，输出 hex
 * @param {string} plain 明文
 * @returns {string} hex 字符串
 */
function encrypt(plain) {
  // sm-crypto 默认 ECB/PKCS#7，与后端 PKCS#5 兼容
  return sm4.encrypt(plain, REQUEST_KEY);
}

/**
 * decrypt 使用响应密钥对 hex 密文解密，输出字符串
 * @param {string} hex 响应密文
 * @returns {string} 明文
 */
function decrypt(hex) {
  return sm4.decrypt(hex, RESPONSE_KEY);
}

/**
 * shouldSkip 判断本次请求是否属于跳过加解密的路径
 * @param {string} url 请求 url（可能是相对/绝对）
 * @returns {boolean}
 */
function shouldSkip(url = '') {
  try {
    const path = url.startsWith('http') ? new URL(url).pathname : url.split('?')[0];
    return SKIP_PREFIXES.some((p) => path.startsWith(p));
  } catch {
    return false;
  }
}

// ============ axios 实例 ============

const http = axios.create({
  baseURL: PROXY_BASE_URL,
  timeout: 30000,
});

// ============ 请求拦截：加密 ============
http.interceptors.request.use((config) => {
  // 文件上传/下载路径 或 FormData 请求：不加密
  if (shouldSkip(config.url) || (typeof FormData !== 'undefined' && config.data instanceof FormData)) {
    return config;
  }

  const method = (config.method || 'get').toLowerCase();

  // 统一将业务参数打包为 JSON 字符串
  const payload =
    method === 'get' || method === 'delete'
      ? JSON.stringify(config.params || {})
      : JSON.stringify(config.data || {});

  const cipherHex = encrypt(payload);

  if (method === 'get' || method === 'delete') {
    config.params = { [DATA_KEY]: cipherHex };
  } else {
    config.data = { [DATA_KEY]: cipherHex };
    config.headers = {
      ...(config.headers || {}),
      'Content-Type': 'application/json;charset=UTF-8',
    };
  }
  return config;
});

// ============ 响应拦截：解密 ============
http.interceptors.response.use(
  (resp) => {
    // 文件下载（非 JSON）或跳过路径：直接透传
    const ct = (resp.headers?.['content-type'] || '').toLowerCase();
    if (shouldSkip(resp.config.url) || !ct.includes('application/json')) {
      return resp;
    }

    const body = resp.data;
    if (body && typeof body === 'object' && typeof body[DATA_KEY] === 'string') {
      const plain = decrypt(body[DATA_KEY]);
      try {
        resp.data = JSON.parse(plain);
      } catch {
        resp.data = plain;
      }
    }
    return resp;
  },
  (err) => Promise.reject(err)
);

// ============ 使用示例 ============

/** GET 示例 */
export async function getUserList(params) {
  const { data } = await http.get('/api/user/list', { params });
  return data;
}

/** POST 示例 */
export async function createUser(body) {
  const { data } = await http.post('/api/user/create', body);
  return data;
}

/** 文件上传示例（自动透传，不加解密） */
export async function uploadFile(file) {
  const form = new FormData();
  form.append('file', file);
  const { data } = await http.post('/upload/avatar', form, {
    headers: { 'Content-Type': 'multipart/form-data' },
  });
  return data;
}

/** 文件下载示例（路径命中 skip-paths，自动透传） */
export async function downloadFile(id) {
  const resp = await http.get(`/download/${id}`, { responseType: 'blob' });
  return resp.data;
}

export default http;
