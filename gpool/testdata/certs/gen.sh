#!/usr/bin/env bash
# 生成 gpool TLS 测试用的自签证书（仅供测试，非生产密钥）。
# 用法：cd testdata/certs && ./gen.sh
set -euo pipefail
cd "$(dirname "$0")"

# 1) 自签 CA 根证书
openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
  -keyout ca.key -out ca.crt \
  -subj "/CN=lgobase-test-ca" \
  -addext "basicConstraints=critical,CA:TRUE" \
  -addext "keyUsage=critical,keyCertSign,cRLSign"

# 2) 服务端证书（SAN 含 localhost + 127.0.0.1，客户端按这两个名验证）
openssl req -newkey rsa:2048 -nodes \
  -keyout server.key -out server.csr \
  -subj "/CN=localhost" \
  -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
  -addext "extendedKeyUsage=serverAuth"
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
  -out server.crt -days 3650 -copy_extensions copy

# 3) 客户端证书（mTLS 用）
openssl req -newkey rsa:2048 -nodes \
  -keyout client.key -out client.csr \
  -subj "/CN=front_router" \
  -addext "extendedKeyUsage=clientAuth"
openssl x509 -req -in client.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
  -out client.crt -days 3650 -copy_extensions copy

rm -f server.csr client.csr ca.srl
echo "OK: ca.crt / server.crt / client.crt 已生成（含对应 .key）"
