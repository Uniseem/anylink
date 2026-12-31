# Uniseem 发版约定

- **macOS** 在维护者自己的 Mac 上本地构建、打包，按需在本机签名和公证。macOS 发版全程不走 CI/CD。
- **其他平台** 由[自建 GitLab 项目](https://gitlab.anylocate.cc/anylocate/anylink) 的 GitLab CI/CD 构建并打包。发版前核对流水线和标签触发条件，避免旧工作流重复构建。
- **GitHub Releases** 只分发成品。从 GitLab 下载对应版本的发布产物，连同本地生成的 macOS 包，核对提交、版本和架构后原样上传。不要在 GitHub Actions 上重新构建或重新打包。
