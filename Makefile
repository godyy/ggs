.PHONY: all protos check-proto-compat gen-errcode check-errcode secret_key run_client run_robot bench-verify bench-update-baseline run_game run_game_worker run_agent run_login run_platform run_world gen_gdconf test-integration docker docker-agent docker-game docker-login docker-platform docker-world

protos:
	cd internal/infra/actor/protocol && make protos
	$(MAKE) gen-errcode

# 校验协议向后兼容(需先 make protos 生成 descriptor.pb). 默认与当前锁文件比对,
# 传 compat_base_lock 可与基线分支锁文件比对, 例如:
#   make check-proto-compat compat_base_lock=/tmp/main.pid.lock.json
check-proto-compat: compat_descriptor_set ?= ./internal/infra/actor/protocol/registry/descriptor.pb
check-proto-compat: compat_base_lock ?= ./internal/infra/actor/protocol/registry/pid.lock.json
check-proto-compat:
	go run ./internal/infra/actor/protocol/tools/gen_pidlock \
		-mode=check \
		-descriptor-set=$(compat_descriptor_set) \
		-lock=$(compat_base_lock)

# 生成错误码汇总文档(需先 make protos 生成 descriptor.pb); 随 make protos 一并刷新.
gen-errcode: errcode_descriptor_set ?= ./internal/infra/actor/protocol/registry/descriptor.pb
gen-errcode: errcode_out ?= ./docs/ops/error-codes.md
gen-errcode:
	go run ./internal/tools/gen_errcode \
		-mode=gen \
		-descriptor-set=$(errcode_descriptor_set) \
		-services-root=. \
		-out=$(errcode_out)

# 校验错误码登记: Actor 协议值唯一且落段位、HTTP 服务内值唯一、const 与映射一致.
# 详见 docs/ops/error-codes.md
check-errcode: errcode_descriptor_set ?= ./internal/infra/actor/protocol/registry/descriptor.pb
check-errcode:
	go run ./internal/tools/gen_errcode \
		-mode=check \
		-descriptor-set=$(errcode_descriptor_set) \
		-services-root=.

secret_key: secret_key_alg := Ed25519
secret_key:
	echo "Generating $(secret_key_alg) key pair..."
	mkdir -p ./bin/secret_key/$(secret_key_alg)
	openssl genpkey -algorithm $(secret_key_alg) -out ./bin/secret_key/$(secret_key_alg)/priv.pem
	openssl pkey -in ./bin/secret_key/$(secret_key_alg)/priv.pem -pubout -out ./bin/secret_key/$(secret_key_alg)/pub.pem

gen_user_token: issuer := dev
gen_user_token: exp := 24h
gen_user_token:
	go run internal/tools/gen_user_token/main.go \
		-pri-pem ./configs/secret_key/auth_priv.pem \
		-issuer $(issuer) \
		-exp $(exp) \
		-user-info "{ \
			\"uid\": \"yy01\" \
		}"

gen_gdconf: excel_path := ./excels
gen_gdconf: enum_file := ./excels/枚举定义.xlsx
gen_gdconf: struct_file := ./excels/结构体定义.xlsx
gen_gdconf: mongo_uri := mongodb://localhost:27017
gen_gdconf: ver := dev
gen_gdconf:
	# 删除internal/gdconf下除了*_ext.go和gdconf.go之外的golang代码文件
	find ./internal/gdconf -name "*.go" ! -name "*_ext.go" ! -name "gdconf.go" -delete

	go run internal/tools/gen_gdconf/main.go \
		-excel-path "$(excel_path)" \
		-enum-file "$(enum_file)" \
		-struct-file "$(struct_file)" \
		-code-path "./internal/gdconf" \
		-version "$(ver)" \
		-mongo-uri "$(mongo_uri)"
	goimports -w ./internal/gdconf
		
run_client: login_url_root := http://localhost:8080/api/v1
run_client: agent_addr := localhost:21001
run_client: uid := yy01
run_client: server_id := 1
run_client:
	go run github.com/godyy/ggs/app/client \
        -login-url-root "$(login_url_root)" \
        -agent-addr "$(agent_addr)" \
        -sign-key-path "./configs/secret_key/auth_priv.pem" \
        -mode client \
        -client-uid "$(uid)" \
        -client-server-id "$(server_id)"

# 机器人压测, 结果落盘到 ./bench/last.json 与 ./bench/last.csv
run_robot: login_url_root := http://localhost:8080/api/v1
run_robot: agent_addr := localhost:21001
run_robot: server_id := 1
run_robot: robot_count := 50
run_robot: robot_interval := 200ms
run_robot: robot_duration := 30s
run_robot: robot_message := Heartbeat
run_robot: robot_stage :=
run_robot:
	go run github.com/godyy/ggs/app/client \
		-login-url-root "$(login_url_root)" \
		-agent-addr "$(agent_addr)" \
		-sign-key-path "./configs/secret_key/auth_priv.pem" \
		-mode robot \
		-robot-server-id $(server_id) \
		-robot-count $(robot_count) \
		-robot-interval $(robot_interval) \
		-robot-duration $(robot_duration) \
		-robot-message "$(robot_message)" \
		$(if $(robot_stage),-robot-stage "$(robot_stage)") \
		-robot-report-file ./bench/last.json \
		-robot-report-csv ./bench/last.csv

# 校验压测结果是否满足阈值, 并在有基线时做回归比对
bench_verify_args ?= -report ./bench/last.json -baseline ./bench/baseline.json -thresholds ./bench/thresholds.json
bench-verify:
	go run ./internal/tools/benchcheck $(bench_verify_args)

# 将最近一次压测结果固化为基线
bench-update-baseline:
	cp ./bench/last.json ./bench/baseline.json

# 黄金链路集成测试(登录 -> 进游 -> 玩法 -> 落盘), 依赖外部服务栈(login/platform/agent/game-worker + redis/mongo/etcd)
test-integration:
	go test -tags=integration -count=1 ./app/client/internal/mode/...

# 数据修复工具: 扫描/修复/校验 game_<serverID> 库中需要版本迁移的文档
# 用法: make dbrepair ARGS="-mongo-uri mongodb://localhost:27017 -db game_1 -coll players -mode scan"
dbrepair:
	go run ./internal/tools/dbrepair $(ARGS)

# 整库备份(通用, 任意库): 按 -db 导出 BSON 归档
# 用法: make backup-db db=game_1 或 make backup-db db=world
backup-db: mongo_uri := mongodb://localhost:27017
backup-db: out_dir := ./backups
backup-db:
	@test -n "$(db)" || (echo "error: db is required"; exit 1)
	./scripts/backup.sh -mongo-uri "$(mongo_uri)" -db "$(db)" -out "$(out_dir)"

# 整库恢复(通用, 任意库): 将归档恢复到 -db
# 用法: make restore-db db=game_1 file=./backups/game_1_xxx.bson.gz [drop=true]
restore-db: mongo_uri := mongodb://localhost:27017
restore-db:
	@test -n "$(db)" || (echo "error: db is required"; exit 1)
	@test -n "$(file)" || (echo "error: file is required"; exit 1)
	./scripts/restore.sh -mongo-uri "$(mongo_uri)" -db "$(db)" -file "$(file)" $(if $(filter true,$(drop)),-drop)

# 整库备份(game 库便捷封装): 按逻辑服 id 推导 game_<server_id>
# 用法: make backup-server server_id=1
backup-server: mongo_uri := mongodb://localhost:27017
backup-server: out_dir := ./backups
backup-server:
	@test -n "$(server_id)" || (echo "error: server_id is required"; exit 1)
	./scripts/backup.sh -mongo-uri "$(mongo_uri)" -db "game_$(server_id)" -out "$(out_dir)"

# 整库恢复(game 库便捷封装): 按逻辑服 id 推导 game_<server_id>
# 用法: make restore-server server_id=1 file=./backups/game_1_xxx.bson.gz [drop=true]
restore-server: mongo_uri := mongodb://localhost:27017
restore-server:
	@test -n "$(server_id)" || (echo "error: server_id is required"; exit 1)
	@test -n "$(file)" || (echo "error: file is required"; exit 1)
	./scripts/restore.sh -mongo-uri "$(mongo_uri)" -db "game_$(server_id)" -file "$(file)" $(if $(filter true,$(drop)),-drop)

run_game: config_path := ./app/game/configs/dev.toml
run_game: server_id := 1
run_game:
	go run github.com/godyy/ggs/app/game \
		-config-path "$(config_path)" \
                -env-server-id "$(server_id)" \
                -env-role fixed

run_game_worker: config_path := ./app/game/configs/dev.toml
run_game_worker: server_id := 1
run_game_worker: worker_id := w1
run_game_worker: state := serving
run_game_worker:
	go run github.com/godyy/ggs/app/game \
		-config-path "$(config_path)" \
		-env-server-id "$(server_id)" \
		-env-role worker \
		-env-worker-id "$(worker_id)" \
		-env-state "$(state)"

run_agent: config_path := ./app/agent/configs/dev.toml
run_agent: server_id := 1
run_agent:
	go run github.com/godyy/ggs/app/agent \
		-config-path "$(config_path)" \
		-env-server-id "$(server_id)"

run_login: config_path := ./app/login/configs/dev.toml
run_login:
	go run github.com/godyy/ggs/app/login \
		-config-path "$(config_path)"

run_platform: config_path := ./app/platform/configs/dev.toml
run_platform: server_id := 1
run_platform:
	go run github.com/godyy/ggs/app/platform \
		-config-path "$(config_path)" \
		-env-server-id "$(server_id)"

run_world: config_path := ./app/world/configs/dev.toml
run_world: server_id := 1
run_world:
	go run github.com/godyy/ggs/app/world \
		-config-path "$(config_path)" \
		-env-server-id "$(server_id)"

docker_services := agent game login platform world
docker_image_prefix ?= ggs
docker_tag ?= dev
docker_file ?= ./Dockerfile
docker_env ?= dev

docker: $(addprefix docker-,$(docker_services))

docker-agent docker-game docker-login docker-platform docker-world:
	DOCKER_BUILDKIT=1 docker build \
		-f "$(docker_file)" \
		--build-arg APP_ENV="$(docker_env)" \
		--target "$(patsubst docker-%,%,$@)" \
		-t "$(docker_image_prefix)/$(patsubst docker-%,%,$@):$(docker_tag)" \
		.
