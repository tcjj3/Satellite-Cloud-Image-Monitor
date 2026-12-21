**引自国家卫星气象中心公告**

> 我中心定于2024年2月1日至3月5日，对风云四号B星实施位置切换和业务调试。3月5日8时，风云四号B星在东经105度恢复业务服务。切换期间，风云四号B星地面应用系统将暂停地面接收与实时数据服务。3月5日对风云四号A星实施位置切换。当日8时起，风云四号A星地面应用系统将停止地面接收与实时数据服务。

# Satellite Cloud Image Monitor

SCIM用于从[国家卫星气象中心](http://www.nsmc.org.cn/nsmc/cn/home/index.html)采集卫星云图（默认采集FY-4B中国区域云图），每15分钟采集一次，新采集的云图存储至镜像目录`./archived`内。当通过Docker镜像使用时，可挂载`/app/archived`至主机目录，以便后续查用。在所采集图像的文件命名中，时间为UTC时间。

*推荐采用Docker部署，若需同时采集多类云图数据，部署多个容器分别配置xmlURL参数即可。*

## 可靠采集增强版

当前代码在原有 XML 清单轮询、按日期归档和 Pushdeer 通知基础上，加入了面向长期无人值守采集的可靠性增强：

- 统一 HTTP client，可配置 HTTP/HTTPS/SOCKS5 代理；
- `.part` 临时文件与 HTTP `Range` / `If-Range` 断点续传；
- 对服务器忽略 Range、`416 Requested Range Not Satisfiable` 等情况进行恢复处理；
- 使用 `Content-Length` / `Content-Range` 与本地文件大小核对传输完整性；
- JPEG EOI 与 PNG IEND 尾部校验，避免把截断图像提升为正式归档文件；
- 同一进程内按 URL 去重并发下载任务，避免监控周期重叠产生重复采集；
- 可配置单图下载重试次数，失败时保留 `.part` 供后续续传；
- 对 XML/图像 URL 做协议规范化和安全的文件名解析。

该增强版已用于长期运行的多产品卫星影像归档实例。实际部署可按不同 XML 产品启动多个独立容器，共享统一归档目录。生产环境的通知密钥、代理地址和其他私有部署参数不包含在仓库中。

### 可靠下载状态机

```text
XML discovery
    -> local archive check
    -> per-URL in-process deduplication
    -> existing .part?
       -> Range / If-Range resume
       -> server ignores Range: restart safely
       -> 416 + local size == remote total: reconcile
    -> size validation
    -> JPEG/PNG tail validation
    -> .part -> final promotion
```

## 一、部署方式

### 1.1 构建运行

```zsh
go build -o main
```

```zsh
./main [可选参数]
```

### 1.2 Docker 部署（当前源码）

本仓库通过 GitHub Actions 对当前 `master` 源码执行测试，并构建 `linux/amd64` 与 `linux/arm64` 镜像发布到 GitHub Container Registry（GHCR）。

#### STEP 1. 拉取当前版本镜像

```bash
docker pull ghcr.io/tcjj3/satellite-cloud-image-monitor:latest
```

#### STEP 2. 运行容器

```bash
docker run -d --restart always \
  --name scim \
  -v /host/path:/app/archived \
  ghcr.io/tcjj3/satellite-cloud-image-monitor:latest \
  -checkCount 5
```

当前镜像使用 `/app/main` 作为 ENTRYPOINT，因此镜像名后直接填写 SCIM 参数，不需要再次写 `./main`。

### 1.3 从当前源码自行构建

如果不使用 GHCR，也可以直接从当前 checkout 构建：

```bash
docker build -t satellite-cloud-image-monitor:local .
```

```bash
docker run -d --restart always \
  --name scim \
  -v /host/path:/app/archived \
  satellite-cloud-image-monitor:local \
  -checkCount 5
```

### 1.4 上游历史预构建镜像

早期项目文档使用过以下 Docker Hub 镜像：

```text
ghcr.io/tcjj3/satellite-cloud-image-monitor:latest
sunwish/satellite_cloud_image_monitor:v1.0.0
```

这些镜像属于上游项目的历史预构建产物，**不能假定包含本仓库当前的可靠采集增强功能**，例如代理配置、`.part`/Range 断点续传、完整性校验、`downloadRetries` 与 `updateInterval`。需要当前功能时，请使用本仓库 GHCR 镜像或从当前源码自行构建。

## 二、运行参数

所有参数均为可选参数。可使用 `./main -h` 查看程序当前支持的参数。

| 参数 | 说明 | 默认值 |
| --- | --- | --- |
| `-xmlURL` | 要轮询的国家卫星气象中心 XML 图像清单地址。一个进程/容器监控一个 XML 产品；同时采集多个产品时建议启动多个实例。 | FY-4B 中国区域云图 XML |
| `-checkCount` | 每轮从 XML 清单头部最多检查的**未被 filterReg 过滤的图像条目数**。被过滤的条目不消耗此计数。增大该值可用于首次部署或补采历史条目。 | `5` |
| `-dateFormat` | 使用 Go time layout 定义归档日期目录。XML 中的时间会按该格式生成子目录。 | `2006/20060102/` |
| `-outputDir` | 归档根目录。实际文件位于 `<outputDir>/<XML产品名>/<dateFormat>/<filename>`。Docker 镜像默认工作目录为 `/app`，因此默认归档位置为 `/app/archived`。 | `./archived` |
| `-filterReg` | 文件名过滤正则。匹配的条目跳过检查与下载，并且**不占用 checkCount**。正则无效时程序继续运行，但禁用过滤。 | `.*thumb.*` |
| `-updateInterval` | XML 清单正常轮询周期，采用 Go duration 格式，例如 `30s`、`5m`、`1h`。XML 获取/解析失败时仍按程序内置逻辑 10 秒后重试。 | `15m` |
| `-proxyURL` | 显式 HTTP 代理。支持 `http://`、`https://`、`socks5://`、`socks5h://`。为空时使用 Go 的环境代理规则（如 `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY`）。 | 空 |
| `-downloadRetries` | 单张图像下载的最大尝试次数。每次失败后按 `attempt × 2s` 退避；已下载内容保留在 `.part` 中供后续 Range 续传。当前实现中设为 `0` 或负数会回退到近乎无限重试。 | `9999999999999` |
| `-notifyBaseUrl` | Pushdeer 通知服务 base URL。仅当它和 `notifyKey` 同时非空时启用启动/错误通知。 | 空 |
| `-notifyKey` | Pushdeer key。属于敏感配置，请通过运行环境传入，不要提交到仓库。 | 空 |
| `-notifyPrefix` | 通知标题前缀，用于多容器部署时区分产品/实例。 | `[CloudMonitor]` |

### 2.1 参数行为说明

#### `checkCount` 与 `filterReg`

程序从 XML 返回顺序的头部开始扫描，直到累计检查了 `checkCount` 个未被过滤的条目。已经存在于归档目录中的文件仍属于“已检查条目”，只是不会重新下载。因此：

- 日常实时监控可使用较小的 `checkCount`；
- 首次部署、停机后追赶或补采历史数据时，可临时增大该值；
- `filterReg` 命中的缩略图等条目不会挤占 `checkCount`。

#### 下载、重试与 `.part`

下载不会直接写入最终文件名，而是先写入 `<filename>.part`：

1. 若 `.part` 已存在，程序根据本地长度发送 HTTP `Range` 请求；
2. 已获得 ETag/Last-Modified 时，后续续传使用 `If-Range`；
3. 若服务器忽略 Range 并返回完整 `200`，程序丢弃旧 partial，从头安全重下，避免错误追加；
4. 若返回 `416` 且远端总长度与本地 partial 长度一致，则在完整性校验通过后提升为正式文件；
5. 使用 Content-Length/Content-Range 核对大小；JPEG 检查 EOI，PNG 检查 IEND；
6. 只有校验通过后才执行 `.part -> final`；
7. 达到重试上限后保留 `.part`，下次重新发现该图像时仍可继续续传。

同一进程中，相同 URL 的下载任务还会被去重，防止下载时间超过轮询周期时重复启动同一任务。

#### URL 规范化

XML 中的图像 URL 在进入下载队列时会进行规范化：

- `//host/path` → `https://host/path`
- `http://host/path` → `https://host/path`
- 已经是 HTTPS 的 URL 保持不变。

文件名从 URL path 提取，不会把 query string 当作文件名的一部分。

### 2.2 运行示例

默认运行：

```bash
./main
```

采集指定产品，并扩大扫描窗口：

```bash
./main \
  -xmlURL "https://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4B/FY4B_AGRI_IMG_DISK_GCLR_NOM.xml" \
  -checkCount 10000 \
  -notifyPrefix "FY4B-full-disk"
```

通过 SOCKS5 代理长期运行，并每 5 分钟轮询：

```bash
./main \
  -proxyURL "socks5://127.0.0.1:1080" \
  -updateInterval 5m \
  -downloadRetries 100
```

Docker 多产品部署时，建议一个容器对应一个 XML 产品，并共享只读逻辑上的统一归档根目录。例如：

```bash
docker run -d --restart always \
  --name scim-fy4b-disk \
  -v /host/satellite_cloud_image:/app/archived \
  ghcr.io/tcjj3/satellite-cloud-image-monitor:latest \
  -xmlURL "https://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4B/FY4B_AGRI_IMG_DISK_GCLR_NOM.xml" \
  -checkCount 10000 \
  -notifyPrefix "FY4B-disk"
```

> 多实例共享归档目录时，建议各实例监控不同 XML 产品。程序的 URL 下载去重是**进程内**机制，不是跨容器分布式锁。

## 三、多产品长期部署建议

SCIM 的运行模型适合将每个 XML 产品视为一个独立采集单元：

```text
XML product A -> SCIM instance A --\
XML product B -> SCIM instance B ----> shared archive root
XML product C -> SCIM instance C --/
```

每个实例只负责自己的 XML 清单、下载状态和进程内去重；所有实例可以挂载同一个归档根目录。程序会在 `outputDir` 下继续按 XML 中的产品名称和日期建立目录，因此不同产品通常自然落入不同目录树。

### 3.1 推荐的实例组织

建议容器名称和通知前缀都显式包含产品身份，例如：

| 用途 | 容器名示例 | 通知前缀示例 |
| --- | --- | --- |
| FY-4B 中国区域 | `scim-fy4b-china` | `[FY4B-China]` |
| FY-4B 全圆盘 | `scim-fy4b-disk` | `[FY4B-Disk]` |
| FY-3D 全球影像 | `scim-fy3d-global` | `[FY3D-Global]` |
| FY-2H 圆盘图 | `scim-fy2h-disk` | `[FY2H-Disk]` |

这样日志、容器状态和错误通知可以直接定位到具体采集任务。

### 3.2 首次补采与稳定巡检

长期部署建议分成两个阶段。

**首次部署 / 停机后补采**

XML 清单通常包含多个历史条目。此时可以临时扩大 `checkCount`：

```bash
./main -checkCount 10000
```

程序会跳过已经存在的最终文件，只下载本地缺失项目。因此较大的扫描窗口可以用于追赶 XML 当前仍保留的历史数据。

**进入稳定巡检后**

确认历史缺口已经补齐后，可把 `checkCount` 调回较小值，例如默认的 `5`，降低每轮无意义的目录检查量。轮询周期则根据产品更新频率设置，例如：

```text
-checkCount 5 -updateInterval 15m
```

如果单张图像下载可能超过一个轮询周期，同一进程内的 URL 去重会阻止该实例再次启动同 URL 的下载任务。

### 3.3 Docker Compose 示例

下面的模板展示多个采集实例共享同一归档目录。新增产品时复制一个 service 并修改 `container_name`、`xmlURL` 和 `notifyPrefix` 即可。

```yaml
services:
  fy4b-china:
    image: ghcr.io/tcjj3/satellite-cloud-image-monitor:latest
    container_name: scim-fy4b-china
    restart: always
    volumes:
      - /host/satellite_cloud_image:/app/archived
    command:
      - -xmlURL
      - https://img.nsmc.org.cn/CLOUDIMAGE/FY4B/AGRI/GCLR/SEC/xml/FY4B-china-72h.xml
      - -checkCount
      - "5"
      - -notifyPrefix
      - "[FY4B-China]"

  fy4b-disk:
    image: ghcr.io/tcjj3/satellite-cloud-image-monitor:latest
    container_name: scim-fy4b-disk
    restart: always
    volumes:
      - /host/satellite_cloud_image:/app/archived
    command:
      - -xmlURL
      - https://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4B/FY4B_AGRI_IMG_DISK_GCLR_NOM.xml
      - -checkCount
      - "5"
      - -notifyPrefix
      - "[FY4B-Disk]"

  fy3d-global:
    image: ghcr.io/tcjj3/satellite-cloud-image-monitor:latest
    container_name: scim-fy3d-global
    restart: always
    volumes:
      - /host/satellite_cloud_image:/app/archived
    command:
      - -xmlURL
      - https://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/GLOBAL.xml
      - -checkCount
      - "5"
      - -notifyPrefix
      - "[FY3D-Global]"
```

如果需要显式代理，可在每个实例的 `command` 中加入 `-proxyURL`；如果代理地址或通知 key 属于私密配置，不建议直接写入公开的 Compose 文件，可使用本地环境变量、私有 override 文件或其他 secret 管理方式。

### 3.4 共享归档与并发边界

多实例共享一个宿主机归档目录是该项目的常见部署方式，但需要理解两个边界：

- URL 去重锁只存在于**单个 SCIM 进程内部**；
- 不同容器之间没有分布式锁，因此不要让多个实例同时监控同一个 XML 产品并写入同一目标目录。

推荐拓扑是 **一个 XML 产品只有一个活动采集实例**，多个不同产品实例共享归档根目录。

归档结构大致如下：

```text
/host/satellite_cloud_image/
├── <product-name-A>/
│   └── 2026/
│       └── 20261222/
├── <product-name-B>/
│   └── 2026/
│       └── 20261222/
└── <product-name-C>/
    └── 2026/
        └── 20261222/
```

### 3.5 运维与恢复

SCIM 的下载状态主要由文件系统本身承载：

- 正式文件存在：认为该图像已完成，不重复下载；
- `.part` 存在：下次发现该图像时尝试续传；
- 容器重启：共享卷中的正式文件和 `.part` 均保留；
- XML 暂时不可用：10 秒后重新请求；
- 单张图像失败：按 `downloadRetries` 重试，最终失败时保留 partial；
- 程序/主机中断：重新启动实例即可继续基于归档目录和 partial 状态工作。

因此生产部署时，真正需要持久化的是 `/app/archived` 对应的宿主机目录，而不是容器自身文件系统。

## 四、XML清单



| 卫星 | 云图数据 | XML地址 |
| --- | --- | --- |
| FY-4B | 中国区域云图 | `http://img.nsmc.org.cn/CLOUDIMAGE/FY4B/AGRI/GCLR/SEC/xml/FY4B-china-72h.xml` |
| FY-4B | 全圆盘云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4B/FY4B_AGRI_IMG_DISK_GCLR_NOM.xml` |
| FY-4A | 中国区域云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/FY4A_AGRI_IMG_REGI_MTCC_GLL.xml` |
| FY-4A | 全圆盘云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/FY4A_AGRI_IMG_DISK_MTCC_NOM.xml` |
| FY-4A | 闪电云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/LMI.xml` |
| FY-4A | 南海区云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/FY4A_AGRI_IMG_REGI_SCS_GLL_C002.xml` |
| FY-4A | 西北太平洋云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/FY4A_AGRI_IMG_REGI_PAC_GLL_C002.xml` |
| FY-4A | 兰勃托投影云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/FY4A_AGRI_IMG_REGI_PCC_LBT_C012.xml` |
| FY-4A | 麦卡托投影云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY4A/FY4A_AGRI_IMG_REGI_PCC_MCT_C012.xml` |
| FY-4A | 中国气象地理区划云图 | `http://img.nsmc.org.cn/CLOUDIMAGE/FY4A/MTCC/SEC/xml/china-72h.xml` |
| FY-3D | MERSI全球影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/GLOBAL.xml` |
| FY-3D | MERSI北极地区影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/POLAR_NORTH.xml` |
| FY-3D | MERSI南极地区影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/POLAR_SOUTH.xml` |
| FY-3D | MERSI“一带一路”区域影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/BR.xml` |
| FY-3D | MERSI中国区影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/CHINA.xml` |
| FY-3D | MERSI中亚影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/CA.xml` |
| FY-3D | MERSI非洲影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/AF.xml` |
| FY-3D | MERSI大洋洲影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/OC.xml` |
| FY-3D | MERSI北美洲影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/NA.xml` |
| FY-3D | MERSI南美洲影像 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY3D/SA.xml` |
| FY-2H | 圆盘图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2H/ETV_NOM.xml` |
| FY-2H | 区域云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2H/ETV_SEC.xml` |
| FY-2H | “丝绸之路经济带”云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2H/P1_IR1.xml` |
| FY-2H | “21世纪海上丝绸之路”云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2H/P2_IR1.xml` |
| FY-2H | 东非与西亚云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2H/P3_IR1.xml` |
| FY-2H | 东欧与中亚云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2H/P4_IR1.xml` |
| FY-2G | 双星动画 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2/FY2_WXCL.xml` |
| FY-2G | 中国区域云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2G/FY2G_LAN_CLC_GRA.xml` |
| FY-2G | 海区云图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2G/FY2G_SEA_CLC_GRA.xml` |
| FY-2G | 圆盘图 | `http://img.nsmc.org.cn/PORTAL/NSMC/XML/FY2G/FY2G_GLB_CLC_GRA.xml` |
