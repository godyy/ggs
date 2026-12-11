#!/usr/bin/env bash
# 整库备份脚本: 按指定库名导出 BSON 归档(gzip 压缩).
# 封装 mongodump, 不与特定库类型耦合, 可备份 game_<id> / world / platform 等任意库.
#
# 用法:
#   scripts/backup.sh -mongo-uri mongodb://localhost:27017 -db game_1 [-out ./backups]
#
# 输出: <out>/<db>_<timestamp>.bson.gz
set -euo pipefail

mongo_uri=""
db_name=""
out_dir="./backups"

usage() {
  echo "Usage: $0 -mongo-uri <uri> -db <name> [-out <dir>]"
  echo "  -mongo-uri  mongo connection uri (required)"
  echo "  -db         database name, e.g. game_1 / world / platform (required)"
  echo "  -out        output directory (default: ./backups)"
  exit 1
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -mongo-uri) mongo_uri="$2"; shift 2 ;;
    -db) db_name="$2"; shift 2 ;;
    -out) out_dir="$2"; shift 2 ;;
    *) echo "unknown arg: $1"; usage ;;
  esac
done

[[ -z "$mongo_uri" ]] && { echo "error: -mongo-uri is required"; usage; }
[[ -z "$db_name" ]] && { echo "error: -db is required"; usage; }

mkdir -p "$out_dir"
archive="${out_dir}/${db_name}_$(date +%Y%m%d_%H%M%S).bson.gz"

echo "[backup] db=${db_name} -> ${archive}"
mongodump --uri="$mongo_uri" \
  --db="$db_name" \
  --archive="$archive" \
  --gzip

echo "[backup] done: ${archive}"
