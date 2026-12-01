# 停止本地 Temperate 后端

开发者可以从任意目录运行 `scripts/stop-backend.sh`。默认以 SIGKILL 结束当前用户从本后端仓库运行的 Temperate TCP 服务，覆盖仓库内的二进制文件、VS Code Go 调试进程以及从仓库根目录或入口目录启动的 `go run` 进程。通过监听进程的可执行路径和工作目录确认归属，兼容自定义监听端口。

`scripts/stop-backend.sh --list` 只列出将处理的 PID。未发现进程时返回成功。脚本依赖本地 `lsof`，供开发调试使用。
