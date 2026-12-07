.PHONY: all protos

protos:
	@echo "generate protos"
	find ./protos -name "*.proto" -exec clang-format -i {} \;
	rm -rf ./pb && mkdir ./pb
	protoc -I=./protos --go_out=./pb --go_opt=paths=source_relative ./protos/**/*.proto
	protoc -I=./protos --descriptor_set_out=./registry/descriptor.pb --include_imports --include_source_info ./protos/**/*.proto
	go run tools/gen_register/main.go -proto-path=. && goimports -w registry/.
	go run tools/gen_pidlock/main.go -mode=gen -descriptor-set=./registry/descriptor.pb -lock=./registry/pid.lock.json
