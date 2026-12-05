<p align="center">
  <img src="android/app/src/main/res/drawable-nodpi/app_brand.png" width="76" height="76" alt="God Region 图标">
</p>

# God Region

给室友和同学小组使用的 Android 应用。打开主页就能看下一节课、大家都有空的时间和最近要交的作业。课表、DDL 和群聊共享在同一个成员空间，通过邀请码加入。

支持 Android 8.0 及以上。当前正式版为 **0.2.12**，预览版为 **0.2.24**。已安装的成员可在「设置 → 应用更新」获取对应版本。

## 界面预览

以下截图取自 0.2.24 的 Android 模拟器，使用演示数据。应用和桌面小组件均支持系统浅色与深色模式。

<table>
  <tr>
    <td align="center"><strong>主页</strong><br><img src="docs/screenshots/home.png" width="256" alt="主页，显示下一节课、共同空闲时间和最近的 DDL"></td>
    <td align="center"><strong>课表</strong><br><img src="docs/screenshots/schedule.png" width="256" alt="课表周视图，按日期和节次排列课程，支持切换成员"></td>
  </tr>
  <tr>
    <td align="center"><strong>DDL</strong><br><img src="docs/screenshots/deadlines.png" width="256" alt="DDL 待完成列表，展示截止日期、成员完成情况和我已完成按钮"></td>
    <td align="center"><strong>群聊 · 深色模式</strong><br><img src="docs/screenshots/chat-dark.png" width="256" alt="深色模式下的群聊、已读状态和悬浮输入框"></td>
  </tr>
</table>

## 功能

| 功能 | 用法 |
| --- | --- |
| 课表 | 从同济教务页面导入或手工录入。支持查看成员的周课表和日列表，查共同课程与空闲时间。导入前可查看差异，导入后可恢复上一版，也可以导出 `.ics` 日历。 |
| DDL | 发布作业时可自由填写课程名，也可从自己的课表选择。选好截止时间和生效成员后，每位成员可独立标记完成或撤销。 |
| 群聊 | 小组内发送文字，查看历史消息与已读状态。 |
| 桌面小组件 | 课表和 DDL 均提供 2×2、4×2、4×4 三种尺寸。课表展示日期、教学周和接下来的课程，DDL 以截止日期为重点展示待完成作业。 |

DDL 默认在北京时间截止日中午 12:00 和截止前两小时提醒，面向仍未完成作业的生效成员。两次提醒都在截止当天，重合时只提醒一次。送达时间受系统通知权限和后台限制影响。

## 开发与构建

- [`android/`](android/) 使用 Kotlin 和 Jetpack Compose。
- [`server/`](server/) 使用 Go、chi 和 SQLite，单进程运行。

Android 构建使用 JDK 21、Gradle 9.7.1 和 Android SDK 37。从仓库根目录运行以下命令。Gradle 通过 `ANDROID_HOME` 或 `android/local.properties` 定位 SDK。

```sh
gradle -p android :app:assembleDebug :app:testDebugUnitTest
```

APK 位于 `android/app/build/outputs/apk/debug/app-debug.apk`。覆盖安装现有版本时，需沿用同一个签名证书，并使用更高的 `versionCode`。

后端使用 Go 1.26 或更高版本。在 `server/` 中运行测试。

```sh
go test ./...
```

## 自建服务

在 `server/` 中构建服务程序和管理工具，首次运行时初始化成员空间。

```sh
mkdir -p bin data
go build -o bin/god-region-api ./cmd/api
go build -o bin/god-region-admin ./cmd/admin
./bin/god-region-admin -cmd init-space -username owner
./bin/god-region-api
```

初始化时终端会显示随机生成的初始密码。在服务器上执行 `./bin/god-region-admin -cmd create-invite -username owner` 可生成一次性邀请码，供其他成员注册。API 默认监听 `127.0.0.1:18080`，可通过 `/healthz` 和 `/readyz` 检查服务。

| 环境变量 | 默认值 |
| --- | --- |
| `GOD_REGION_ADDR` | `127.0.0.1:18080` |
| `GOD_REGION_DB` | `data/god-region.db` |
| `GOD_REGION_UPLOADS` | 数据库所在目录下的 `uploads/` |

在手机上连接自建服务时，通过反向代理提供 HTTPS 并转发 WebSocket，再将 [Android 构建配置](android/app/build.gradle.kts)中的 `API_BASE` 改为你的 HTTPS 地址，重新打包。部署或升级前备份 SQLite 数据库、同目录的 `jwt.key` 和附件目录。从早期版本升级时，迁移 8 会移除旧餐饮功能的数据。

## 应用内发布

使用 `god-region-admin -cmd publish-release` 登记已签名的 APK、版本号、证书指纹和更新说明。传入 `-preview-user-ids` 可向指定成员发布预览版。预览确认后，用 `-cmd promote-release -release-id` 及 `-notes` 转为正式版，沿用同一个 APK。每次发布前核对 APK 的签名与 SHA-256。
