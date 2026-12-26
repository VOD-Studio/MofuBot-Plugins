# 报告安全问题

请通过 [GitHub 私密报告](https://github.com/VOD-Studio/MofuBot-Plugins/security/advisories/new) 说明插件名称、版本、来源、影响与复现方法，不要提交密钥、订阅地址里的令牌或真实对话。宿主本身的问题请向 [MofuBot](https://github.com/VOD-Studio/MofuBot/security/advisories/new) 报告。

插件和 MofuBot 使用同一个系统用户，独立进程不是沙箱。只安装可信来源的包。目录里的 SHA-256 用来检查下载的文件是否与目录一致，不能证明发布者可信。
