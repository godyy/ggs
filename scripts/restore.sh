#!/usr/bin/env bash
# 整库恢复脚本: 将 mongodump 归档恢复到指定库.
# 封装 mongorestore, 不与特定库类型耦合, 可恢复 game_<id> / world / platform 等任意库.
# 支持 --drop 覆盖恢复(默认不 drop, 仅 upsert).
#
# 用法:
#   scripts/restore.sh -mongo-uri mongodb://localhost:27017 -db game_1 -file ./backups/game_1_xxx.bson.gz [-drop]
#
# 注意: -drop 会删除目标库中归档里存在的集合, 恢复前请确认.
set -euo pipefail

mongo_uri=""
db_name=""
file=""
drop=false

usage() {
  echo "Usage: $0 -mongo-uri <uri> -db <name> -file <archive> [-drop]"
  echo "  -mongo-uri  mongo connection uri (required)"
  echo "  -db         target database name, e.g. game_1 / world / platform (required)"
  echo "  -file       mongodump archive path (.bson.gz) (required)"
  echo "  -drop       drop collections before restore (default: upsert only)"
  exit 1
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -mongo-uri) mongo_uri="$2"; shift 2 ;;
    -db) db_name="$2"; shift 2 ;;
    -file) file="$2"; shift 2 ;;
    -drop) drop=true; shift ;;
    *) echo "unknown arg: $1"; usage ;;
  esac
done

[[ -z "$mongo_uri" ]] && { echo "error: -mongo-uri is required"; usage; }
[[ -z "$db_name" ]] && { echo "error: -db is required"; usage; }
[[ -z "$file" ]] && { echo "error: -file is required"; usage; }
[[ ! -f "$file" ]] && { echo "error: file not found: $file"; exit 1; }

echo "[restore] ${file} -> db=${db_name} (drop=${drop})"
args=(--uri="$mongo_uri" --nsInclude="${db_name}.*" --archive="$file" --gzip)
if $drop; then
  args+=(--drop)
fi
mongorestore "${args[@]}"

echo "[restore] done"
