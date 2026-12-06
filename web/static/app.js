const { createApp, computed, nextTick, watch, markRaw } = Vue;

const textEncoder = new TextEncoder();
const textDecoder = new TextDecoder();

const ModalShell = {
  name: "ModalShell",
  props: {
    modalClass: { type: [String, Array, Object], default: "" },
    overlayClass: { type: String, default: "" },
    title: { type: String, default: "" },
    ariaLabel: { type: String, default: "" },
    closeOnEscape: { type: Boolean, default: true }
  },
  emits: ["close"],
  data() {
    return { visible: true };
  },
  computed: {
    resolvedWidth() {
      const classes = Array.isArray(this.modalClass) ? this.modalClass.join(" ") : String(this.modalClass || "");
      if (classes.includes("project-modal") || classes.includes("management-modal")) return "min(1120px, calc(100vw - 24px))";
      if (classes.includes("help-modal")) return "min(960px, calc(100vw - 24px))";
      if (classes.includes("wide")) return "min(980px, calc(100vw - 24px))";
      return "min(580px, calc(100vw - 24px))";
    }
  },
  methods: {
    close() { this.visible = false; }
  },
  template: `
  <el-dialog v-model="visible" :class="['ops-dialog', modalClass]" :modal-class="overlayClass || undefined" :width="resolvedWidth" :aria-label="ariaLabel || title || undefined" append-to-body destroy-on-close :close-on-click-modal="true" :close-on-press-escape="closeOnEscape" @closed="$emit('close')">
    <template v-if="title || $slots.head" #header><slot name="head"><span class="ops-dialog-title">{{ title }}</span></slot></template>
    <div class="ops-dialog-body"><slot></slot></div>
    <template v-if="$slots.footer" #footer><slot name="footer"></slot></template>
  </el-dialog>
  `
};

const emptyProject = () => ({
  name: "", containerName: "", env: "dev", mode: "managed", runtime: "custom",
  imageMode: "pull", imageRepo: "", imageTag: "latest", buildContext: "", dockerfile: "",
  gitEnabled: false, gitUrl: "", gitRemote: "origin", gitBranch: "dev", gitSubmodules: false,
  workspacePath: "", codePath: ".", workingDir: "", ports: [], envVars: {}, secretEnvKeys: [],
  volumes: [], prepareDirs: [], managedFiles: [], restartPolicy: "always", notes: "", version: 0
});

const projectGuide = [
  {
    title: "推荐填写顺序",
    intro: "按 1 基本信息 → 2 代码来源 → 3 运行镜像 → 4 端口 → 5 环境变量 → 6 挂载 → 7 文件与目录 → 8 备注预览 填写。Git 项目在“代码来源”启用同步；纯镜像项目工作区留空。保存只写平台配置，不会创建或重启容器；第一次创建容器要回项目详情点“更新部署”。"
  },
  {
    title: "基础信息",
    items: [
      { name: "项目名称", text: "平台里显示和搜索用的名字，可以重复。建议用“业务名-环境”，方便一眼看出用途。", example: "dahua-api-dev" },
      { name: "容器名", text: "Docker 实际容器名，必须全局唯一，保存后不能修改。", example: "dahua-api-dev" },
      { name: "环境", text: "用于筛选和区分配置，只允许字母、数字、点、下划线、横线。", example: "dev / test / prod" },
      { name: "模式", text: "可部署：平台创建、重建和更新容器；仅接管：只管理已有容器，适合 compose 或手工启动的容器。", example: "新项目一般选可部署" }
    ]
  },
  {
    title: "代码来源",
    items: [
      { name: "工作区目录 workspacePath", text: "服务器上项目工作区的绝对路径，必须位于 OPS_PROJECTS_ROOTS 下。Git 代码、工作区资源和宿主机资源都以它为参照。纯镜像项目可以留空。", example: "/srv/apps/dahua-api" },
      { name: "代码子目录 codePath", text: "相对工作区的代码目录，Git 会检出到这里，默认 . 表示工作区本身就是代码目录。代码放在 src、app 等子目录时填写子目录名；挂载来源选“代码目录”时以它为根。", example: ". 或 src" },
      { name: "Git 同步", text: "开启后每次部署会 fetch 并 reset 到指定分支，代码检出到 工作区/codePath；关闭则直接使用现有目录，也可以完全不挂载代码、只用镜像启动。" },
      { name: "Git URL", text: "完整 clone 地址。SSH 方式需要服务器已配置能访问仓库的 key。", example: "git@gitlab.example.com:group/repo.git" },
      { name: "Remote", text: "远程仓库名，通常保持 origin。", example: "origin" },
      { name: "Branch", text: "要部署的分支名，不要带 origin/。部署会 reset --hard 到该分支，已跟踪文件的本地修改会被丢弃。", example: "dev / main" },
      { name: "Git 子模块", text: "仓库包含 submodule 时开启，部署会执行递归初始化和更新。" }
    ]
  },
  {
    title: "运行镜像",
    items: [
      { name: "项目类型标记 runtime key", text: "仅用于列表标记，不会自动生成端口、挂载、runtime 目录或配置文件。部署始终以当前表单里的镜像、端口、环境变量和挂载为准。" },
      { name: "重启策略", text: "always：退出后自动拉起；unless-stopped：手动停止后不自动拉起；no：不自动重启；on-failure：失败自动重启；on-failure:5：失败时最多重启 5 次。" },
      { name: "镜像来源", text: "pull：拉取仓库镜像；build：用项目内 Dockerfile 构建；local：直接使用本机已有镜像。" },
      { name: "镜像仓库 / 名称", text: "pull/build 填不含 tag 的镜像名；local 可以填 repo:tag 或镜像 ID。", example: "registry.example.com/group/app" },
      { name: "镜像版本 tag", text: "pull/build 的版本号；local 通常留空。", example: "latest / 20261205" },
      { name: "容器工作目录", text: "容器内的绝对路径；留空使用镜像默认值。Yii 常见 /application，Python 常见 /app。", example: "/application" },
      { name: "构建上下文", text: "仅 build 模式：相对代码目录的构建目录，. 表示代码目录根。", example: "." },
      { name: "Dockerfile", text: "仅 build 模式：相对构建上下文的 Dockerfile 路径。", example: "Dockerfile" }
    ]
  },
  {
    title: "端口与环境变量",
    items: [
      { name: "端口映射", text: "左边是宿主机端口，右边是容器内端口；hostIP 可限制监听地址，留空表示所有地址。避免和本机已有端口冲突。", example: "8080 → 80/tcp" },
      { name: "环境变量", text: "每个变量一行：填写变量名和值；需要打码的变量勾选“敏感”。支持添加多个变量，敏感变量清单由勾选项自动生成。", example: "APP_ENV=dev；DB_PASSWORD=******（勾选敏感）" },
      { name: "敏感标记", text: "只影响 API、预览、日志和审计中的显示，不改变容器里的真实值。变量名必须符合字母、数字、下划线格式，且不能以数字开头。" }
    ]
  },
  {
    title: "挂载",
    items: [
      { name: "来源类型", text: "workspace：相对工作区；code：相对代码目录；host：允许的宿主机绝对路径，可以是目录或单个文件；volume：Docker 命名卷。挂载不会创建目录或文件。" },
      { name: "来源 source", text: "workspace/code 填相对路径；host 填绝对路径；volume 填卷名。", example: "." },
      { name: "容器内路径 target", text: "容器里的绝对路径。", example: "/application" },
      { name: "只读 readOnly", text: "勾选后容器只能读，不能改挂载内容；配置文件、hosts 等建议只读。" }
    ]
  },
  {
    title: "文件与目录",
    items: [
      { name: "准备目录 prepare_dirs", text: "部署时创建或 chmod 目录，和挂载完全独立。基准可选工作区、代码目录或宿主绝对路径；目录不存在会创建，已存在会重新应用权限。Yii2 基础版通常配置 runtime，高级版分别配置 api/runtime 和 console/runtime。", example: "code:runtime、code:api/runtime、code:console/runtime、workspace:var/cache" },
      { name: "准备目录权限", text: "权限支持 0000-7777 任意八进制。递归时分别设置目录权限和文件权限，避免把普通文件全部变成可执行；递归会跳过 .git 和符号链接。", example: "目录 0775，文件 0644" },
      { name: "托管文件", text: "由管理员把完整 config.json、htpasswd 等文件粘贴到平台。保存到数据库，部署时写入所选基准目录；写文件和 Docker 挂载分开。项目列表、详情、任务和日志不回显内容；管理员再次编辑时通过单独接口加载。", example: "base=code path=docker/config/config.json；纯镜像项目可用 base=host path=/srv/app-config/项目/config.json" },
      { name: "托管文件权限", text: "权限支持任意八进制，已存在文件也会按配置重新 chmod。单个文件最多 256 KiB，最多 32 个。新文件必须填写完整内容；编辑已保存文件时留空表示保持原内容。", example: "htpasswd 用 0600，普通配置用 0640" }
    ]
  },
  {
    title: "纯镜像项目配置文件和 htpasswd",
    items: [
      { name: "适用场景", text: "镜像里已经有代码，不需要 Git，也不挂载项目源码，但需要把完整 config.json、htpasswd 放进容器。工作区留空即可，不需要伪造一个 Git 目录。", example: "nginx / php-fpm / 业务基础镜像" },
      { name: "第一步：写文件", text: "在“托管文件”里把基准选为“宿主绝对路径”，分别添加 /srv/app-config/项目/config.json 和 /srv/app-config/项目/htpasswd，粘贴完整内容；配置通常 0640，htpasswd 用 0600。平台会在部署时创建父目录并写入。", example: "base=host path=/srv/app-config/my-app/config.json" },
      { name: "第二步：挂载", text: "在“挂载”里来源类型选“宿主绝对路径”：可以挂载整个目录到 /etc/app-config，也可以把单个 config.json、htpasswd 分别挂到容器内的目标文件。部署顺序是先写文件、再复核挂载源、最后创建容器。", example: "/srv/app-config/my-app → /etc/app-config；或 /srv/app-config/my-app/htpasswd → /etc/nginx/htpasswd" },
      { name: "权限范围", text: "OPS_ALLOWED_HOST_PATHS 必须包含 /srv/app-config，并在启动前创建该目录；这里只允许平台读写明确列出的宿主路径，不会放开整个文件系统。", example: "OPS_ALLOWED_HOST_PATHS=/etc/hosts,/srv/app-config" }
    ]
  },
  {
    title: "保存前检查",
    items: [
      { name: "备注", text: "只给平台使用者看的说明，不参与部署。" },
      { name: "docker create 预览", text: "保存前检查最终参数；敏感变量会打码。保存不会启动容器，第一次要回项目详情点“更新部署”。" }
    ]
  },
  {
    title: "常见问题",
    items: [
      { name: "项目类型怎么选", text: "只是展示标记，不影响部署。Yii2 / PHP / Python 按实际选择，纯镜像或不确定时选自定义；需要哪些目录、挂载和文件，全部由管理员显式配置。" },
      { name: "保存后为什么没启动", text: "新建项目只保存配置。回项目详情点“更新部署”，平台才会拉代码/镜像并创建容器。" },
      { name: "能不能直接复制", text: "可以。管理员在列表或详情里点“复制配置”时，会复制镜像、环境变量、挂载、文件与目录以及托管文件的完整内容，并自动给出不冲突的名称、容器名、工作区和宿主端口；保存前仍可调整。" },
      { name: "compose 容器怎么办", text: "用“扫描纳管”，模式选“仅接管”，不要用新建项目手工重建 compose 容器。" }
    ]
  }
];

function shellQuote(value) {
  value = String(value);
  if (/^[A-Za-z0-9_./:@%+=,-]+$/.test(value)) return value;
  return "'" + value.replace(/'/g, "'\\''") + "'";
}

function encodeText(value) {
  const bytes = textEncoder.encode(value);
  let binary = "";
  for (let index = 0; index < bytes.length; index += 8192) {
    binary += String.fromCharCode(...bytes.subarray(index, index + 8192));
  }
  return btoa(binary);
}

function decodeText(value) {
  const binary = atob(value || "");
  return textDecoder.decode(Uint8Array.from(binary, character => character.charCodeAt(0)));
}

function decodeBytes(value) {
  const binary = atob(value || "");
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index);
  return bytes;
}

const app = createApp({
  data() {
    return {
      booting: true, user: null, csrf: "", permissions: {}, activePage: "projects",
      loginForm: { username: "", password: "" }, loginError: "", busy: false,
      passwordForm: { currentPassword: "", newPassword: "", confirmPassword: "" },
      projects: [], projectPage: { total: 0, page: 1, pageSize: 50, summary: {} }, filters: { q: "", status: "", env: "" }, projectsLoading: false, projectsRequestId: 0,
      selectedIds: [], projectDetail: null, detailTab: "overview", detailLogs: "", detailBusy: false, detailLoading: false, detailRequestId: 0,
      system: null, systemError: "", systemTimer: null, systemLoading: false,
      jobs: [], jobPage: { total: 0, page: 1, pageSize: 50 }, jobView: null, jobLog: "", jobStream: null, jobListTimer: null, jobsLoading: false, jobsRequestId: 0,
      users: [], userForm: { username: "", password: "" }, userModal: false,
      audit: [], auditPage: { total: 0, page: 1, pageSize: 50 }, auditFilters: { action: "", result: "" },
      projectModal: false, projectForm: emptyProject(), projectModalError: "", projectModalSaving: false,
      projectCopyFrom: "", projectCopyWarnings: [], showFieldHints: true, helpModal: false, projectGuide,
      dialog: null, dialogResolve: null,
      discoverModal: false, discoverLoading: false, discoverItems: [], discoverQuery: "", discoverAll: true,
      adoptModal: false, adoptItem: null, adoptSaving: false, adoptError: "",
      adoptForm: { containerName: "", name: "", workspacePath: "", codePath: ".", mode: "managed", runtime: "custom", env: "dev", gitEnabled: false, gitUrl: "", gitBranch: "dev", gitRemote: "origin", workingDir: "" },
      resourceModes: ["0600", "0640", "0644", "0660", "0750", "0755", "0770", "0775", "0777"],
      terminal: null, terminalFit: null, terminalSocket: null, terminalDecoder: null, terminalError: ""
    };
  },
  computed: {
    isAdmin() { return this.user && this.user.role === "admin"; },
    pageTitle() {
      return ({ projects: "项目", jobs: "任务", users: "用户", audit: "审计", system: "主机" })[this.activePage] || "控制台";
    },
    runningCount() { return Number(this.projectPage.summary && this.projectPage.summary.running) || 0; },
    projectSummaryTotal() { return Number(this.projectPage.summary && this.projectPage.summary.total) || 0; },
    errorCount() {
      const summary = this.projectPage.summary || {};
      return ["error", "conflict", "missing", "unknown"].reduce((total, status) => total + (Number(summary[status]) || 0), 0);
    },
    projectTotalPages() { return Math.max(1, Math.ceil(this.projectPage.total / this.projectPage.pageSize)); },
    jobTotalPages() { return Math.max(1, Math.ceil(this.jobPage.total / this.jobPage.pageSize)); },
    auditTotalPages() { return Math.max(1, Math.ceil(this.auditPage.total / this.auditPage.pageSize)); },
    allSelectedOnPage() { return this.projects.length > 0 && this.projects.every(project => this.selectedIds.includes(project.id)); },
    selectedOnPageCount() { return this.projects.filter(project => this.selectedIds.includes(project.id)).length; },
    pageSelectionIndeterminate() { return this.selectedOnPageCount > 0 && this.selectedOnPageCount < this.projects.length; },
    detailProject() { return this.projectDetail && this.projectDetail.project ? this.projectDetail.project : null; },
    detailDrawerOpen: {
      get() { return !!this.projectDetail; },
      set(value) { if (!value) this.closeDetail(); }
    },
    overlayOpen() { return !!(this.projectDetail || this.projectModal || this.helpModal || this.dialog || this.discoverModal || this.adoptModal || this.jobView || this.userModal); },
    modalOverDrawer() { return !!(this.projectDetail && (this.projectModal || this.helpModal || this.dialog || this.discoverModal || this.adoptModal || this.jobView || this.userModal)); },
    previewCommand() { return this.buildPreview(this.projectForm); }
  },
  watch: {
    overlayOpen(value) { document.body.classList.toggle("modal-open", value); },
    modalOverDrawer(value) { document.body.classList.toggle("modal-over-drawer", value); },
    user(value) { if (!value) this.resetSessionState(); }
  },
  async mounted() {
    try {
      await this.loadSession();
    } catch (err) {
      this.loginError = err.status === 401 ? "" : (err.message || "无法连接服务，请稍后重试");
    } finally {
      this.booting = false;
    }
      this.startSystemPolling();
    window.addEventListener("visibilitychange", this.onVisibility);
  },
  beforeUnmount() {
    window.removeEventListener("visibilitychange", this.onVisibility);
    this.stopSystemPolling();
    this.stopJobListPolling();
    this.closeTerminal();
    this.closeJobStream();
    this.cancelAllDialogs();
    if (window.ElementPlus && ElementPlus.ElMessage) ElementPlus.ElMessage.closeAll();
    document.body.classList.remove("modal-open");
    document.body.classList.remove("modal-over-drawer");
  },
  methods: {
    async request(path, options = {}) {
      const opts = { ...options, credentials: "same-origin", headers: { ...(options.headers || {}) } };
      if (opts.body !== undefined && typeof opts.body !== "string") {
        opts.body = JSON.stringify(opts.body);
      }
      if (opts.body !== undefined) opts.headers["Content-Type"] = "application/json";
      if (options.method && options.method !== "GET" && this.csrf) opts.headers["X-CSRF-Token"] = this.csrf;
      const response = await fetch(path, opts);
      const contentType = response.headers.get("content-type") || "";
      let payload = null;
      if (contentType.includes("application/json")) {
        payload = await response.json();
      } else {
        payload = await response.text();
      }
      if (!response.ok) {
        if (response.status === 401 && !path.endsWith("/auth/login")) {
          this.user = null;
          this.csrf = "";
        }
        let message = typeof payload === "string" ? payload : (payload && payload.message);
        if (!message && payload && payload.code) message = payload.code;
        const error = new Error(message || `请求失败 (${response.status})`);
        error.payload = payload;
        error.status = response.status;
        throw error;
      }
      return payload;
    },
    notify(message, isError = false) {
      const service = window.ElementPlus && ElementPlus.ElMessage;
      if (!service) return;
      service({
        message: String(message || ""),
        type: isError ? "error" : "success",
        duration: isError ? 6000 : 3200,
        showClose: true,
        grouping: true
      });
    },
    handleError(err) {
      if (err.status === 401) {
        this.user = null;
        this.loginError = "登录已失效，请重新登录";
      } else {
        this.notify(err.message || String(err), true);
      }
    },
    async loadSession() {
      const data = await this.request("/api/auth/me");
      this.setSession(data);
      if (!data.user.mustChangePassword) this.loadInitialData();
    },
    setSession(data) {
      this.user = data.user;
      this.csrf = data.csrfToken || "";
      this.permissions = data.permissions || {};
    },
    resetSessionState() {
      this.stopSystemPolling();
      this.closeDetail();
      this.closeJobView();
      this.cancelAllDialogs();
      this.activePage = "projects";
      this.csrf = "";
      this.permissions = {};
      this.projects = [];
      this.projectPage = { total: 0, page: 1, pageSize: 50, summary: {} };
      this.filters = { q: "", status: "", env: "" };
      this.projectsLoading = false;
      this.projectsRequestId += 1;
      this.selectedIds = [];
      this.detailTab = "overview";
      this.detailLogs = "";
      this.detailBusy = false;
      this.detailLoading = false;
      this.terminalError = "";
      this.system = null;
      this.systemError = "";
      this.systemLoading = false;
      this.jobs = [];
      this.jobPage = { total: 0, page: 1, pageSize: 50 };
      this.jobLog = "";
      this.users = [];
      this.userForm = { username: "", password: "" };
      this.userModal = false;
      this.audit = [];
      this.auditPage = { total: 0, page: 1, pageSize: 50 };
      this.auditFilters = { action: "", result: "" };
      this.projectModal = false;
      this.projectForm = emptyProject();
      this.projectModalError = "";
      this.projectModalSaving = false;
      this.projectCopyFrom = "";
      this.projectCopyWarnings = [];
      this.showFieldHints = true;
      this.helpModal = false;
      this.discoverModal = false;
      this.discoverLoading = false;
      this.discoverItems = [];
      this.discoverQuery = "";
      this.discoverAll = true;
      this.adoptModal = false;
      this.adoptItem = null;
      this.adoptSaving = false;
      this.adoptError = "";
      this.adoptForm = { containerName: "", name: "", workspacePath: "", codePath: ".", mode: "managed", runtime: "custom", env: "dev", gitEnabled: false, gitUrl: "", gitBranch: "dev", gitRemote: "origin", workingDir: "" };
      this.passwordForm = { currentPassword: "", newPassword: "", confirmPassword: "" };
      this.loginForm = { username: "", password: "" };
      this.busy = false;
    },
    loadInitialData() {
      this.loadProjects();
      this.loadSystem();
      if (this.isAdmin) this.loadUsers();
    },
    async login() {
      this.loginError = "";
      this.busy = true;
      try {
        const data = await this.request("/api/auth/login", { method: "POST", body: this.loginForm });
        this.setSession(data);
        this.loginForm.password = "";
        if (!data.user.mustChangePassword) {
          this.activePage = "projects";
          this.loadInitialData();
        }
      } catch (err) {
        this.loginError = err.message || "登录失败";
      } finally {
        this.busy = false;
      }
    },
    async changePassword() {
      this.loginError = "";
      if (this.passwordForm.newPassword !== this.passwordForm.confirmPassword) {
        this.loginError = "两次输入的新密码不一致";
        return;
      }
      this.busy = true;
      try {
        await this.request("/api/auth/change-password", { method: "POST", body: {
          currentPassword: this.passwordForm.currentPassword, newPassword: this.passwordForm.newPassword
        }});
        this.user = null;
        this.csrf = "";
        this.loginError = "密码已修改，请使用新密码重新登录";
        this.passwordForm = { currentPassword: "", newPassword: "", confirmPassword: "" };
      } catch (err) {
        this.loginError = err.message || "修改密码失败";
      } finally {
        this.busy = false;
      }
    },
    async logout() {
      try {
        await this.request("/api/auth/logout", { method: "POST", body: {} });
      } catch (err) {
        console.warn("logout request failed", err);
      }
      this.user = null;
      this.csrf = "";
      this.stopSystemPolling();
      this.stopJobListPolling();
      this.closeTerminal();
      this.closeJobStream();
    },
    switchPage(page) {
      if (page !== "projects") this.closeDetail();
      if (page !== "jobs") this.closeJobView();
      if (page !== "jobs") this.stopJobListPolling();
      this.activePage = page;
      this.startSystemPolling();
      if (page === "projects") this.loadProjects();
      if (page === "jobs") this.loadJobs();
      if (page === "users") this.loadUsers();
      if (page === "audit") this.loadAudit();
      if (page === "system") this.loadSystem();
    },
    onVisibility() {
      if (document.hidden) {
        this.stopSystemPolling();
        this.stopJobListPolling();
      } else {
        this.startSystemPolling();
        if (this.activePage === "jobs") this.loadJobs();
      }
    },
    stopSystemPolling() {
      clearInterval(this.systemTimer);
      this.systemTimer = null;
    },
    startSystemPolling() {
      this.stopSystemPolling();
      if (!this.user || !["projects", "system"].includes(this.activePage)) return;
      this.systemTimer = setInterval(() => {
        if (!document.hidden && (this.activePage === "projects" || this.activePage === "system")) this.loadSystem();
      }, 15000);
    },
    async loadProjects() {
      const requestID = ++this.projectsRequestId;
      this.projectsLoading = true;
      try {
        const params = new URLSearchParams({
          page: String(this.projectPage.page), pageSize: String(this.projectPage.pageSize),
          q: this.filters.q, status: this.filters.status, env: this.filters.env
        });
        const data = await this.request("/api/projects?" + params.toString());
        if (requestID !== this.projectsRequestId) return;
        this.projects = data.items || [];
        this.projectPage = { total: data.total || 0, page: data.page || 1, pageSize: data.pageSize || 50, summary: data.summary || {} };
        const totalPages = Math.max(1, Math.ceil(this.projectPage.total / this.projectPage.pageSize));
        if (this.projectPage.page > totalPages) {
          this.projectPage.page = totalPages;
          this.loadProjects();
          return;
        }
        this.selectedIds = this.selectedIds.filter(id => this.projects.some(item => item.id === id));
        this.startSystemPolling();
        if (this.projectDetail && !this.projects.some(item => item.id === this.projectDetail.id)) {
          this.projectDetail = null;
        }
      } catch (err) {
        if (requestID === this.projectsRequestId) this.handleError(err);
      } finally {
        if (requestID === this.projectsRequestId) this.projectsLoading = false;
      }
    },
    filterProjects() { this.projectPage.page = 1; this.loadProjects(); },
    goProjectPage(page) {
      if (page < 1 || page > this.projectTotalPages) return;
      this.projectPage.page = page; this.loadProjects();
    },
    async loadSystem() {
      if (this.systemLoading) return;
      this.systemLoading = true;
      try {
        this.system = await this.request("/api/system");
        this.systemError = "";
      } catch (err) {
        this.systemError = err.message || "指标读取失败";
      } finally {
        this.systemLoading = false;
      }
    },
    async openDiscover() {
      this.discoverModal = true;
      this.discoverItems = [];
      await this.loadDiscover();
    },
    closeDiscover() {
      this.discoverModal = false;
    },
    async loadDiscover() {
      this.discoverLoading = true;
      try {
        const params = new URLSearchParams({ all: String(this.discoverAll), q: this.discoverQuery || "" });
        const data = await this.request("/api/containers/discover?" + params.toString());
        this.discoverItems = data.items || [];
      } catch (err) {
        this.handleError(err);
      } finally {
        this.discoverLoading = false;
      }
    },
    openAdopt(item) {
      this.adoptItem = item;
      this.adoptError = "";
      this.adoptForm = {
        containerName: item.name, name: item.name, workspacePath: item.workspacePath || "", codePath: ".",
        mode: item.composeProject ? "observed" : "managed",
        runtime: "custom",
        env: "dev", gitEnabled: false, gitUrl: "", gitBranch: "dev", gitRemote: "origin", workingDir: ""
      };
      this.discoverModal = false;
      this.adoptModal = true;
    },
    closeAdopt() {
      this.adoptModal = false;
    },
    async submitAdopt() {
      if (!this.adoptForm.name.trim()) {
        this.adoptError = "项目名称不能为空";
        return;
      }
      if (!this.adoptForm.env.trim()) {
        this.adoptError = "环境不能为空";
        return;
      }
      if (this.adoptForm.gitEnabled && !this.adoptForm.workspacePath) {
        this.adoptError = "启用 Git 时必须填写工作区目录";
        return;
      }
      this.adoptSaving = true;
      this.adoptError = "";
      try {
        const form = this.adoptForm;
        await this.request(`/api/containers/${encodeURIComponent(form.containerName)}/adopt`, { method: "POST", body: {
          name: form.name, workspacePath: form.workspacePath, codePath: form.codePath || ".", mode: form.mode, runtime: form.runtime, env: form.env,
          gitEnabled: !!form.gitEnabled, gitUrl: form.gitUrl, gitBranch: form.gitBranch, gitRemote: form.gitRemote,
          workingDir: form.workingDir
        }});
        this.adoptModal = false;
        this.notify("容器已纳管");
        await this.loadProjects();
      } catch (err) {
        this.adoptError = err.message || "纳管失败";
      } finally {
        this.adoptSaving = false;
      }
    },
    isSelected(id) { return this.selectedIds.includes(id); },
    toggleSelect(id, checked) {
      if (!checked) this.selectedIds = this.selectedIds.filter(item => item !== id);
      else if (!this.isSelected(id)) this.selectedIds = [...this.selectedIds, id];
    },
    toggleAllOnPage(checked) {
      const ids = this.projects.map(item => item.id);
      if (checked) this.selectedIds = Array.from(new Set([...this.selectedIds, ...ids]));
      else this.selectedIds = this.selectedIds.filter(id => !ids.includes(id));
    },
    openDialog(config) {
      if (this.dialog) return Promise.resolve(null);
      return new Promise(resolve => this.showDialog({ config, resolve }));
    },
    showDialog(request) {
      const config = request.config;
      const choices = (config.choices || []).map(item => ({ ...item }));
      this.dialogResolve = request.resolve;
      this.dialog = {
        title: config.title || "确认操作",
        message: config.message || "",
        details: config.details || [],
        tone: config.tone || "primary",
        confirmText: config.confirmText || "确认",
        cancelText: config.cancelText || "取消",
        input: !!config.input,
        inputLabel: config.inputLabel || "确认内容",
        inputPlaceholder: config.inputPlaceholder || "",
        inputType: config.inputType || "text",
        inputHint: config.inputHint || "",
        inputValue: "",
        inputError: "",
        validate: config.validate || null,
        checkboxes: (config.checkboxes || []).map(item => ({ ...item, value: !!item.value })),
        choices,
        choiceValue: config.choiceValue || (choices[0] ? choices[0].key : "")
      };
    },
    acceptDialog() {
      if (!this.dialog) return;
      const value = (this.dialog.inputValue || "").trim();
      if (this.dialog.input && this.dialog.validate) {
        const error = this.dialog.validate(value);
        if (error) {
          this.dialog.inputError = error;
          return;
        }
      }
      const checks = {};
      (this.dialog.checkboxes || []).forEach(item => { checks[item.key] = !!item.value; });
      this.finishDialog({ input: value, checks, choice: this.dialog.choiceValue || "" });
    },
    cancelDialog() { this.finishDialog(null); },
    finishDialog(result) {
      const resolve = this.dialogResolve;
      this.dialogResolve = null;
      this.dialog = null;
      if (resolve) resolve(result);
    },
    cancelAllDialogs() {
      const resolve = this.dialogResolve;
      this.dialogResolve = null;
      this.dialog = null;
      if (resolve) resolve(null);
    },
    async batch(action) {
      if (!this.selectedIds.length) return this.notify("请先选择项目", true);
      const actionText = this.actionText(action);
      const result = await this.openDialog({
        title: `${actionText}项目`,
        message: `确认${actionText}选中的 ${this.selectedIds.length} 个项目？`,
        confirmText: actionText,
        tone: action === "stop" ? "danger" : "primary"
      });
      if (!result) return;
      try {
        const data = await this.request("/api/projects/batch", { method: "POST", body: { action, projectIds: this.selectedIds }});
        this.notify(`已创建任务 #${data.jobId}`);
        this.switchPage("jobs");
      } catch (err) { this.handleError(err); }
    },
    async projectAction(project, action) {
      const actionText = this.actionText(action);
      const result = await this.openDialog({
        title: `${actionText}项目`,
        message: `确认${actionText}项目 ${project.name}？`,
        confirmText: actionText,
        tone: action === "stop" ? "danger" : "primary"
      });
      if (!result) return;
      try {
        await this.request(`/api/projects/${project.id}/${action}`, { method: "POST", body: {} });
        this.notify(`${project.name}: ${actionText}成功`);
        await this.loadProjects();
        if (this.projectDetail && this.projectDetail.id === project.id) await this.refreshDetail(project.id);
      } catch (err) { this.handleError(err); }
    },
    projectRowCommand(command, project) {
      if (command === "copy") {
        this.openCopy(project);
        return;
      }
      if (command === "deploy") {
        this.deployProject(project);
        return;
      }
      if (["start", "stop", "restart"].includes(command)) this.projectAction(project, command);
    },
    actionText(action) { return ({ start: "启动", stop: "停止", restart: "重启", deploy: "更新部署" })[action] || action; },
    async openDetail(project) {
      this.closeTerminal();
      this.detailTab = "overview";
      this.detailLogs = "";
      this.detailBusy = false;
      this.terminalError = "";
      this.projectDetail = project;
      this.detailLoading = true;
      const id = project.id;
      const requestID = ++this.detailRequestId;
      try {
        const detail = await this.request(`/api/projects/${id}`);
        if (requestID === this.detailRequestId && this.projectDetail && this.projectDetail.id === id) this.projectDetail = detail;
      } catch (err) {
        if (requestID === this.detailRequestId && this.projectDetail && this.projectDetail.id === id) this.notify(err.message || "读取项目详情失败", true);
      } finally {
        if (requestID === this.detailRequestId && this.projectDetail && this.projectDetail.id === id) this.detailLoading = false;
      }
    },
    async refreshDetail(id) {
      if (this.detailLoading) return;
      const requestID = ++this.detailRequestId;
      this.detailLoading = true;
      try {
        const detail = await this.request(`/api/projects/${id}`);
        if (requestID !== this.detailRequestId || !this.projectDetail || this.projectDetail.id !== id) return;
        this.projectDetail = detail;
        if (this.detailTab === "logs") await this.loadDetailLogs();
      } catch (err) {
        if (requestID === this.detailRequestId && this.projectDetail && this.projectDetail.id === id) this.notify(err.message || "读取项目详情失败", true);
      } finally {
        if (requestID === this.detailRequestId && this.projectDetail && this.projectDetail.id === id) this.detailLoading = false;
      }
    },
    closeDetail() { this.closeTerminal(); this.detailRequestId += 1; this.projectDetail = null; this.detailLoading = false; },
    setDetailTab(tab) {
      if (tab !== "terminal") this.closeTerminal();
      this.detailTab = tab;
      if (tab === "logs") this.loadDetailLogs();
      if (tab === "terminal") nextTick(() => this.openTerminal());
    },
    async loadDetailLogs() {
      if (!this.projectDetail) return;
      const id = this.projectDetail.id;
      this.detailBusy = true;
      try {
        const logs = await this.request(`/api/projects/${id}/logs?tail=500`);
        if (this.projectDetail && this.projectDetail.id === id) this.detailLogs = logs;
      } catch (err) {
        if (this.projectDetail && this.projectDetail.id === id) this.detailLogs = err.message;
      } finally {
        if (this.projectDetail && this.projectDetail.id === id) this.detailBusy = false;
      }
    },
    async deployProject(project) {
      if (!this.permissions.canDeploy) return this.notify("当前配置不允许更新部署", true);
      const checkboxes = [
        { key: "confirmReset", label: "允许丢弃本地修改", description: "启用 Git 时，必要时允许执行 git reset --hard；不勾选时，工作区有改动会阻止部署。" },
        { key: "confirmSpecDrift", label: "允许覆盖规格漂移", description: "现有容器的端口、挂载、环境变量等与项目配置不一致时，允许按项目配置重建。" }
      ];
      if (this.isAdmin && project.status === "conflict") {
        checkboxes.push({
          key: "claimExisting",
          label: "允许接管同名容器",
          description: "目标容器存在但没有平台标签时，把旧容器作为备份并在部署成功后替换。"
        });
      }
      const result = await this.openDialog({
        title: `更新部署 ${project.name}`,
        message: "部署会同步 Git（如已启用）、准备镜像并重建容器；旧容器会先保留为备份。",
        details: ["失败时会尽量恢复旧容器。", "部署期间不能编辑这个项目。"],
        checkboxes,
        confirmText: "开始部署",
        tone: "primary"
      });
      if (!result) return;
      const confirmReset = !!result.checks.confirmReset;
      const confirmSpecDrift = !!result.checks.confirmSpecDrift;
      const claimExisting = !!result.checks.claimExisting;
      try {
        const data = await this.request(`/api/projects/${project.id}/deploy`, { method: "POST", body: {
          version: project.version, confirmReset, confirmSpecDrift, claimExisting
        }});
        this.notify(`部署任务 #${data.jobId} 已创建`);
        this.switchPage("jobs");
      } catch (err) { this.handleError(err); }
    },
    async removeProject(project) {
      const canDeleteContainer = project.mode === "managed";
      const choices = [{
        key: "config",
        label: "只删除平台配置",
        description: "保留现有容器、工作区和镜像。"
      }];
      if (canDeleteContainer) {
        choices.push({
          key: "container",
          label: "同时删除容器",
          description: "同时删除 Docker 容器；named volume、工作区和镜像保留。"
        });
      }
      const result = await this.openDialog({
        title: `删除项目 ${project.name}`,
        message: "请选择删除范围，并输入项目名确认。",
        details: ["平台不会删除工作区目录、镜像或 named volume。"],
        choices,
        choiceValue: "config",
        input: true,
        inputLabel: `输入项目名 ${project.name} 确认`,
        inputPlaceholder: project.name,
        inputHint: "输入必须完全一致。",
        confirmText: "删除项目",
        tone: "danger",
        validate: value => value === project.name ? "" : `请输入 ${project.name}`
      });
      if (!result) return;
      try {
        const deleteContainer = result.choice === "container";
        await this.request(`/api/projects/${project.id}?deleteContainer=${deleteContainer}`, { method: "DELETE" });
        this.notify("项目已删除"); this.closeDetail(); await this.loadProjects();
      } catch (err) { this.handleError(err); }
    },
    async openCreate() {
      this.projectForm = emptyProject();
      this.projectModalError = "";
      this.projectCopyFrom = "";
      this.projectCopyWarnings = [];
      this.openProjectModal();
    },
    async openEdit(project) {
      try {
        const [data, saved] = await Promise.all([
          this.request(`/api/projects/${project.id}/edit`),
          this.request(`/api/projects/${project.id}/managed-files`)
        ]);
        const source = JSON.parse(JSON.stringify(data.project || {}));
        const contents = new Map((saved.items || []).map(file => [this.managedFileKey(file), file.content || ""]));
        source.managedFiles = (source.managedFiles || []).map(file => ({ ...file, content: contents.get(this.managedFileKey(file)) || "" }));
        this.projectForm = { ...emptyProject(), ...source, version: source.version || project.version };
        this.projectForm.workspacePath = source.workspacePath || "";
        this.projectForm.codePath = source.codePath || ".";
        this.projectForm.prepareDirs = (source.prepareDirs || []).map(item => this.normalizePrepareDir(item));
        this.projectModalError = "";
        this.projectCopyFrom = "";
        this.projectCopyWarnings = [];
        this.openProjectModal(true);
      } catch (err) { this.handleError(err); }
    },
    async openCopy(project) {
      if (!this.isAdmin || !project) return;
      try {
        const preview = await this.request(`/api/projects/${project.id}/copy-preview`);
        const source = JSON.parse(JSON.stringify(preview.project || {}));
        const suggestions = preview.suggestions || {};
        if (!source.name || !source.containerName) return this.notify("源项目配置不完整", true);
        source.name = suggestions.name || source.name;
        source.containerName = suggestions.containerName || source.containerName;
        source.workspacePath = suggestions.workspacePath || "";
        source.ports = (suggestions.ports || []).map(item => ({ ...item }));
        delete source.id;
        delete source.createdAt;
        delete source.updatedAt;
        source.version = 0;
        if ((source.managedFiles || []).length) {
          source.managedFiles = (source.managedFiles || []).map(file => ({
            base: file.base || "workspace", path: file.path, mode: file.mode || "0644", content: file.content || "",
            hasContent: true, size: file.size || 0
          }));
        } else {
          source.managedFiles = [];
        }
        source.codePath = source.codePath || ".";
        source.prepareDirs = (source.prepareDirs || []).map(item => this.normalizePrepareDir(item));
        if (this.projectDetail && this.projectDetail.id === project.id) this.closeDetail();
        this.projectForm = { ...emptyProject(), ...source };
        this.projectModalError = "";
        this.projectCopyFrom = project.name;
        this.projectCopyWarnings = suggestions.warnings || [];
        this.openProjectModal();
      } catch (err) { this.handleError(err); }
    },
    openProjectModal(keepDetail = false) {
      this.closeTerminal();
      if (!keepDetail) {
        this.detailRequestId += 1;
        this.projectDetail = null;
        this.detailLoading = false;
      }
      this.projectModal = true;
    },
    closeProjectModal() {
      this.projectModal = false;
    },
    addPort() { this.projectForm.ports.push({ host: 8080, container: 80, protocol: "tcp", hostIp: "" }); },
    removePort(index) { this.projectForm.ports.splice(index, 1); },
    addVolume() { this.projectForm.volumes.push({ source: "", sourceType: this.projectForm.workspacePath ? "code" : "host", target: "", readOnly: false }); },
    removeVolume(index) { this.projectForm.volumes.splice(index, 1); },
    normalizePrepareDir(item) {
      return {
        base: item.base || "workspace", path: item.path || "", mode: item.mode || "0775", recursive: !!item.recursive,
        dirMode: item.dirMode || item.mode || "0775", fileMode: item.fileMode || "0644"
      };
    },
    addPrepareDir() { this.projectForm.prepareDirs.push({ base: this.projectForm.workspacePath ? "workspace" : "host", path: "", mode: "0775", recursive: false, dirMode: "0775", fileMode: "0644" }); },
    removePrepareDir(index) { this.projectForm.prepareDirs.splice(index, 1); },
    managedFileKey(file) { return (file.base || "workspace") + "|" + (file.path || ""); },
    addManagedFile(base = "workspace", path = "") { this.projectForm.managedFiles.push({ base, path, mode: "0644", content: "", hasContent: false, size: 0 }); },
    addManagedFileSuggestion(path, base = "code") {
      if ((this.projectForm.managedFiles || []).some(file => this.managedFileKey(file) === base + "|" + path)) {
        this.notify("该托管文件已存在", true);
        return;
      }
      this.addManagedFile(base, path);
    },
    removeManagedFile(index) { this.projectForm.managedFiles.splice(index, 1); },
    formatBytes(value) {
      const size = Number(value) || 0;
      if (size < 1024) return size + " B";
      if (size < 1024 * 1024) return (size / 1024).toFixed(1) + " KiB";
      return (size / 1024 / 1024).toFixed(1) + " MiB";
    },
    envEntries() {
      const secretKeys = this.projectForm.secretEnvKeys || [];
      return Object.entries(this.projectForm.envVars || {}).map(([key, value]) => ({
        key, value, secret: secretKeys.includes(key)
      }));
    },
    addEnvVar() {
      if (!this.projectForm.envVars) this.projectForm.envVars = {};
      let key = "NEW_VAR";
      let index = 2;
      while (Object.prototype.hasOwnProperty.call(this.projectForm.envVars || {}, key)) {
        key = "NEW_VAR_" + index++;
      }
      this.projectForm.envVars[key] = "";
    },
    removeEnvVar(key) {
      delete this.projectForm.envVars[key];
      this.projectForm.secretEnvKeys = (this.projectForm.secretEnvKeys || []).filter(item => item !== key);
    },
    renameEnvKey(oldKey, nextKey) {
      if (!this.projectForm.envVars) this.projectForm.envVars = {};
      const key = String(nextKey || "").trim();
      if (!key || key === oldKey) return;
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) {
        this.notify("变量名只能使用字母、数字和下划线，且不能以数字开头", true);
        this.projectForm.envVars = { ...this.projectForm.envVars };
        return;
      }
      if (Object.prototype.hasOwnProperty.call(this.projectForm.envVars, key)) {
        this.notify("变量名已存在", true);
        this.projectForm.envVars = { ...this.projectForm.envVars };
        return;
      }
      this.projectForm.envVars = Object.fromEntries(Object.entries(this.projectForm.envVars).map(([itemKey, value]) => (
        itemKey === oldKey ? [key, value] : [itemKey, value]
      )));
      this.projectForm.secretEnvKeys = (this.projectForm.secretEnvKeys || []).map(item => item === oldKey ? key : item);
    },
    setEnvValue(key, value) {
      if (!this.projectForm.envVars) this.projectForm.envVars = {};
      this.projectForm.envVars[key] = value;
    },
    setEnvSecret(key, checked) {
      const keys = new Set(this.projectForm.secretEnvKeys || []);
      if (checked) keys.add(key); else keys.delete(key);
      this.projectForm.secretEnvKeys = Array.from(keys);
    },
    imageReference(form) {
      const repo = String(form.imageRepo || "").trim();
      const tag = String(form.imageTag || "").trim();
      if (!repo) return "";
      if (!tag) return repo;
      const hasTag = repo.includes("@") || repo.lastIndexOf(":") > repo.lastIndexOf("/");
      if (hasTag) return repo;
      return repo + ":" + tag;
    },
    imageHasTag(repo) {
      repo = String(repo || "").trim();
      return repo.includes("@") || repo.lastIndexOf(":") > repo.lastIndexOf("/");
    },
    isAbsoluteHostPath(value) { return String(value || "").startsWith("/"); },
    isRelativeResourcePath(value) {
      const path = String(value || "").trim();
      if (!path || path.startsWith("/")) return false;
      return !path.split("/").includes("..") && !path.split("/").includes(".git");
    },
    validFileMode(value) {
      const mode = String(value || "").replace(/^0o/i, "");
      return /^[0-7]{1,4}$/.test(mode) && parseInt(mode, 8) <= 0o7777;
    },
    validVolumeName(value) { return /^[A-Za-z0-9][A-Za-z0-9_.-]*$/.test(String(value || "")); },
    validHostIP(value) {
      const text = String(value || "").trim();
      if (!text) return true;
      return !/\s/.test(text) && /^[0-9a-fA-F:.]+$/.test(text);
    },
    validateProjectForm(form) {
      const name = String(form.name || "").trim();
      if (!name) return "项目名称不能为空";
      if ([...name].length > 100) return "项目名称不能超过 100 个字符";
      if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(String(form.containerName || "").trim())) {
        return "容器名必须以字母或数字开头，只能包含字母、数字、点、下划线和横线";
      }
      if (!/^[A-Za-z0-9._-]{1,32}$/.test(String(form.env || "").trim())) {
        return "环境标识只能包含字母、数字、点、下划线或横线";
      }
      if (!["managed", "observed"].includes(form.mode)) return "模式必须是可部署或仅接管";
      if (!["yii2", "php", "python", "custom"].includes(form.runtime)) return "项目类型标记无效";
      if (!["pull", "build", "local"].includes(form.imageMode)) return "镜像来源无效";
      if (!["always", "unless-stopped", "no", "on-failure"].includes(form.restartPolicy) && !/^on-failure:[1-9][0-9]*$/.test(String(form.restartPolicy || ""))) {
        return "重启策略无效";
      }

      const imageRepo = String(form.imageRepo || "").trim();
      if (form.mode === "managed" && !imageRepo) return "可部署项目必须填写镜像名称";
      if (imageRepo && (imageRepo.startsWith("-") || /[\s\x00]/.test(imageRepo))) return "镜像名称无效";
      if (imageRepo && form.imageMode === "pull" && !form.imageTag && !this.imageHasTag(imageRepo)) return "pull 模式必须填写镜像 tag，或在镜像名中直接带上 tag";
      if (form.imageMode === "build") {
        if (imageRepo && !form.imageTag && !this.imageHasTag(imageRepo)) return "build 模式必须填写镜像 tag，或在镜像名中直接带上 tag";
        if (!String(form.buildContext || "").trim()) return "build 模式必须填写构建上下文";
        if (form.buildContext && !this.isRelativeResourcePath(form.buildContext)) return "构建上下文必须是代码目录下的相对路径";
        if (form.dockerfile && !this.isRelativeResourcePath(form.dockerfile)) return "Dockerfile 必须是相对路径";
      }

      const workspace = String(form.workspacePath || "").trim();
      const codePath = String(form.codePath || ".").trim() || ".";
      const needsWorkspace = !!form.gitEnabled || form.imageMode === "build" ||
        (form.volumes || []).some(volume => ["workspace", "code"].includes(volume.sourceType)) ||
        (form.prepareDirs || []).some(dir => ["workspace", "code"].includes(dir.base)) ||
        (form.managedFiles || []).some(file => ["workspace", "code"].includes(file.base || "workspace"));
      if (workspace && !this.isAbsoluteHostPath(workspace)) return "工作区目录必须是宿主机绝对路径";
      if (needsWorkspace && !workspace) return "使用 Git、构建或工作区/代码目录资源时必须填写工作区目录";
      if (!this.isRelativeResourcePath(codePath)) {
        return "代码子目录必须是工作区下的相对路径（默认 . 表示工作区根目录）";
      }
      if (!workspace && codePath !== ".") return "填写代码子目录时必须先填写工作区目录";
      if (form.workingDir && (!this.isAbsoluteHostPath(form.workingDir) || form.workingDir.split("/").includes(".."))) {
        return "容器工作目录必须是容器内绝对路径";
      }
      if (form.gitEnabled) {
        if (!workspace) return "启用 Git 时必须填写工作区目录";
        if (!String(form.gitUrl || "").trim()) return "启用 Git 时必须填写 Git URL";
        if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(String(form.gitRemote || "").trim())) return "Git Remote 名称无效";
        if (!String(form.gitBranch || "").trim() || /[\s]/.test(String(form.gitBranch || ""))) return "Git 分支名不能为空或包含空白";
      }

      const envKeys = Object.keys(form.envVars || {});
      for (const key of envKeys) {
        if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) return `环境变量名 ${key} 无效`;
        if (String(form.envVars[key] || "").includes("\x00")) return `环境变量 ${key} 包含非法字符`;
      }
      for (const key of form.secretEnvKeys || []) {
        if (!envKeys.includes(key)) return `敏感变量 ${key} 不在环境变量列表中`;
      }
      for (const [index, port] of (form.ports || []).entries()) {
        const host = Number(port.host);
        const container = Number(port.container);
        if (!Number.isInteger(host) || !Number.isInteger(container) || host < 1 || host > 65535 || container < 1 || container > 65535) {
          return `第 ${index + 1} 个端口必须在 1-65535 之间`;
        }
        if (!["tcp", "udp"].includes(port.protocol)) return `第 ${index + 1} 个端口协议无效`;
        if (!this.validHostIP(port.hostIp)) return `第 ${index + 1} 个端口绑定 IP 无效`;
      }
      for (const [index, volume] of (form.volumes || []).entries()) {
        if (!["workspace", "code", "host", "volume"].includes(volume.sourceType)) return `第 ${index + 1} 个挂载来源类型无效`;
        if (!String(volume.target || "").trim() || !this.isAbsoluteHostPath(volume.target)) return `第 ${index + 1} 个挂载目标必须是容器内绝对路径`;
        if (volume.target.split("/").includes("..") || /[,\x00\n\r]/.test(volume.target)) return `第 ${index + 1} 个挂载目标包含非法字符`;
        if (volume.sourceType === "host") {
          if (!this.isAbsoluteHostPath(volume.source)) return `第 ${index + 1} 个挂载来源必须是宿主绝对路径`;
        } else if (volume.sourceType === "volume") {
          if (!this.validVolumeName(volume.source)) return `第 ${index + 1} 个命名卷名称无效`;
        } else if (!this.isRelativeResourcePath(volume.source)) {
          return `第 ${index + 1} 个挂载来源必须是工作区/代码目录下的相对路径`;
        }
      }
      for (const [index, dir] of (form.prepareDirs || []).entries()) {
        if (!["workspace", "code", "host"].includes(dir.base)) return `第 ${index + 1} 个准备目录基准无效`;
        if (dir.base === "host") {
          if (!this.isAbsoluteHostPath(dir.path)) return `第 ${index + 1} 个准备目录必须是宿主绝对路径`;
        } else if (!this.isRelativeResourcePath(dir.path) && dir.path !== ".") {
          return `第 ${index + 1} 个准备目录必须是工作区/代码目录下的相对路径`;
        }
        if (!this.validFileMode(dir.mode)) return `第 ${index + 1} 个准备目录权限无效`;
        if (dir.recursive && (!this.validFileMode(dir.dirMode) || !this.validFileMode(dir.fileMode))) {
          return `第 ${index + 1} 个递归目录权限无效`;
        }
      }
      for (const [index, file] of (form.managedFiles || []).entries()) {
        if (!["workspace", "code", "host"].includes(file.base || "workspace")) return `第 ${index + 1} 个托管文件基准无效`;
        if (!String(file.path || "").trim()) return "托管文件路径不能为空";
        if ((file.base || "workspace") === "host") {
          if (!this.isAbsoluteHostPath(file.path)) return `托管文件 ${file.path} 必须是宿主绝对路径`;
        } else if (!this.isRelativeResourcePath(file.path)) {
          return `托管文件 ${file.path} 必须是工作区/代码目录下的相对路径`;
        }
        if (!this.validFileMode(file.mode)) return `托管文件 ${file.path} 权限无效`;
        if (!file.hasContent && !String(file.content || "").length) return `托管文件 ${file.path} 是新文件，必须粘贴完整内容`;
        if (new TextEncoder().encode(String(file.content || "")).length > 256 * 1024) return `托管文件 ${file.path} 超过 256 KiB`;
      }
      return "";
    },
    buildPreview(form) {
      if (!form.imageRepo) return "填写 imageRepo / imageTag 后生成预览";
      const joinPath = (base, code, value) => {
        const root = base === "code" ? [form.workspacePath, code && code !== "." ? code : ""].filter(Boolean).join("/") : form.workspacePath;
        return [String(root || "").replace(/\/$/, ""), String(value || "").replace(/^\.\/?/, "")].filter(Boolean).join("/");
      };
      let command = "docker create --name " + (form.containerName || "<container-name>");
      if (form.restartPolicy) command += " --restart " + form.restartPolicy;
      command += " --label com.docker-ops.managed=true --label com.docker-ops.project-id=<项目ID>";
      (form.ports || []).forEach(port => {
        const hostIP = port.hostIp ? (port.hostIp.includes(":") ? `[${port.hostIp}]` : port.hostIp) + ":" : "";
        command += ` -p ${hostIP}${port.host}:${port.container}/${port.protocol}`;
      });
      Object.entries(form.envVars || {}).forEach(([key, value]) => {
        const shown = (form.secretEnvKeys || []).includes(key) ? "********" : value;
        command += ` -e ${shellQuote(key + "=" + shown)}`;
      });
      (form.volumes || []).forEach(volume => {
        let source = volume.source;
        const sourceType = volume.sourceType;
        if (sourceType === "workspace" || sourceType === "code") source = joinPath(sourceType, form.codePath, source);
        command += ` --mount type=${sourceType === "volume" ? "volume" : "bind"},source=${shellQuote(source)},target=${shellQuote(volume.target)}`;
        if (volume.readOnly) command += ",readonly";
      });
      if (form.workingDir) command += " --workdir " + shellQuote(form.workingDir);
      command += ` ${this.imageReference(form)}`;
      const resources = [];
      (form.prepareDirs || []).forEach(dir => {
        resources.push(`# directory ${dir.base || "workspace"}:${dir.path || ""} mode=${dir.mode || "0775"}${dir.recursive ? ` recursive dir=${dir.dirMode || dir.mode || "0775"} file=${dir.fileMode || "0644"}` : ""}`);
      });
      (form.managedFiles || []).forEach(file => {
        resources.push(`# file ${file.base || "workspace"}:${file.path || ""} mode=${file.mode || "0644"} content=${file.hasContent ? "saved" : "new"}`);
      });
      if (resources.length) command += "\n\n# 部署前文件与目录（与挂载独立）\n" + resources.join("\n");
      return command;
    },
    async saveProject() {
      this.projectModalError = "";
      const form = this.projectForm;
      const validationError = this.validateProjectForm(form);
      if (validationError) {
        this.projectModalError = validationError;
        return;
      }
      this.projectModalSaving = true;
      try {
        const envVars = { ...(form.envVars || {}) };
        const secretEnvKeys = (form.secretEnvKeys || []).filter(key => Object.prototype.hasOwnProperty.call(envVars, key));
        const payload = {
          name: form.name, containerName: form.containerName, env: form.env, mode: form.mode, runtime: form.runtime,
          imageMode: form.imageMode, imageRepo: form.imageRepo, imageTag: form.imageTag, buildContext: form.buildContext,
          dockerfile: form.dockerfile, gitEnabled: !!form.gitEnabled, gitUrl: form.gitUrl, gitRemote: form.gitRemote,
          gitBranch: form.gitBranch, gitSubmodules: !!form.gitSubmodules, workspacePath: form.workspacePath, codePath: form.codePath || ".",
          workingDir: form.workingDir,
          ports: form.ports || [], envVars, secretEnvKeys,
          volumes: (form.volumes || []).map(volume => ({
            source: volume.source, sourceType: volume.sourceType,
            target: volume.target, readOnly: !!volume.readOnly
          })),
          prepareDirs: (form.prepareDirs || []).map(dir => ({
            base: dir.base || "workspace", path: dir.path || "", mode: dir.mode || "0775", recursive: !!dir.recursive,
            dirMode: dir.dirMode || dir.mode || "0775", fileMode: dir.fileMode || "0644"
          })),
          managedFiles: (form.managedFiles || []).map(file => ({
            base: file.base || "workspace", path: file.path.trim(), mode: file.mode || "0644", content: file.content || ""
          })),
          restartPolicy: form.restartPolicy, notes: form.notes || ""
        };
        if (form.id) {
          payload.version = form.version;
          await this.request("/api/projects/" + form.id, { method: "PUT", body: payload });
        } else {
          await this.request("/api/projects", { method: "POST", body: payload });
        }
        this.closeProjectModal();
        this.notify("项目已保存");
        await this.loadProjects();
        if (form.id && this.projectDetail && this.projectDetail.id === form.id) await this.refreshDetail(form.id);
      } catch (err) {
        this.projectModalError = err.message || "保存失败";
      } finally { this.projectModalSaving = false; }
    },
    async loadJobs() {
      const requestID = ++this.jobsRequestId;
      this.jobsLoading = true;
      try {
        const data = await this.request(`/api/jobs?page=${this.jobPage.page}&pageSize=${this.jobPage.pageSize}`);
        if (requestID !== this.jobsRequestId) return;
        this.jobs = data.items || [];
        this.jobPage = { total: data.total || 0, page: data.page || 1, pageSize: data.pageSize || 50 };
        this.scheduleJobListPolling();
      } catch (err) {
        if (requestID === this.jobsRequestId) this.handleError(err);
      } finally {
        if (requestID === this.jobsRequestId) this.jobsLoading = false;
      }
    },
    stopJobListPolling() {
      clearTimeout(this.jobListTimer);
      this.jobListTimer = null;
    },
    scheduleJobListPolling() {
      this.stopJobListPolling();
      if (this.activePage !== "jobs" || document.hidden) return;
      const active = this.jobs.some(job => ["queued", "running"].includes(job.status));
      if (!active) return;
      this.jobListTimer = setTimeout(() => {
        if (this.activePage === "jobs" && !document.hidden) this.loadJobs();
      }, 4000);
    },
    goJobPage(page) { if (page < 1 || page > this.jobTotalPages) return; this.jobPage.page = page; this.loadJobs(); },
    closeJobStream() {
      if (this.jobStream) { this.jobStream.close(); this.jobStream = null; }
    },
    async openJob(job) {
      try {
        const data = await this.request("/api/jobs/" + job.id);
        this.jobView = data.job;
        this.jobLog = data.log || "";
        this.closeJobStream();
        if (!["success", "failed", "interrupted"].includes(data.job.status)) {
          const offset = textEncoder.encode(this.jobLog).length;
          const source = new EventSource("/api/jobs/" + job.id + "/stream?offset=" + encodeURIComponent(offset));
          source.addEventListener("log", event => {
            try {
              this.jobLog += JSON.parse(event.data).text || "";
            } catch (err) {
              console.warn("parse job log event failed", err);
            }
          });
          source.addEventListener("done", event => {
            try {
              this.jobView.status = JSON.parse(event.data).status;
            } catch (err) {
              console.warn("parse job done event failed", err);
            }
            this.closeJobStream(); this.loadJobs();
          });
          source.onerror = () => { /* EventSource retries automatically while open. */ };
          this.jobStream = markRaw(source);
        }
      } catch (err) { this.handleError(err); }
    },
    closeJobView() {
      this.closeJobStream();
      this.jobView = null;
    },
    async loadUsers() {
      if (!this.isAdmin) return;
      try { const data = await this.request("/api/users"); this.users = data.items || []; }
      catch (err) { this.handleError(err); }
    },
    openCreateUser() { this.userForm = { username: "", password: "" }; this.userModal = true; },
    closeUserModal() {
      this.userModal = false;
      this.userForm = { username: "", password: "" };
    },
    async createUser() {
      if (!this.userForm.username.trim()) return this.notify("用户名不能为空", true);
      if (!this.userForm.password) return this.notify("临时密码不能为空", true);
      if (this.userForm.password.length < 12) return this.notify("临时密码至少 12 位", true);
      try {
        await this.request("/api/users", { method: "POST", body: this.userForm });
        this.userModal = false; this.notify("操作账号已创建"); await this.loadUsers();
      } catch (err) { this.handleError(err); }
    },
    async toggleUser(user) {
      const verb = user.disabled ? "启用" : "禁用";
      const result = await this.openDialog({
        title: `${verb}用户`,
        message: `确认${verb}用户 ${user.username}？`,
        confirmText: verb,
        tone: user.disabled ? "primary" : "danger"
      });
      if (!result) return;
      try { await this.request(`/api/users/${user.id}/status`, { method: "PATCH", body: { disabled: !user.disabled }}); await this.loadUsers(); }
      catch (err) { this.handleError(err); }
    },
    async resetUserPassword(user) {
      const result = await this.openDialog({
        title: `重置 ${user.username} 的密码`,
        message: "设置临时密码后，该用户的旧会话会立即失效，下次登录必须修改密码。",
        input: true,
        inputLabel: "临时密码",
        inputType: "password",
        inputPlaceholder: "至少 12 位",
        inputHint: "长度 12-72 字节。",
        confirmText: "重置密码",
        tone: "danger",
        validate: value => {
          if (value.length < 12) return "临时密码至少 12 位";
          if (new TextEncoder().encode(value).length > 72) return "临时密码不能超过 72 字节";
          return "";
        }
      });
      if (!result) return;
      try { await this.request(`/api/users/${user.id}/reset-password`, { method: "POST", body: { password: result.input }}); this.notify("密码已重置，旧会话已失效"); }
      catch (err) { this.handleError(err); }
    },
    async loadAudit() {
      if (!this.isAdmin) return;
      try {
        const params = new URLSearchParams({ page: String(this.auditPage.page), pageSize: String(this.auditPage.pageSize), action: this.auditFilters.action, result: this.auditFilters.result });
        const data = await this.request("/api/audit?" + params.toString());
        this.audit = data.items || [];
        this.auditPage = { total: data.total || 0, page: data.page || 1, pageSize: data.pageSize || 50 };
      } catch (err) { this.handleError(err); }
    },
    goAuditPage(page) { if (page < 1 || page > this.auditTotalPages) return; this.auditPage.page = page; this.loadAudit(); },
    async openExternalLink(value) {
      let target;
      try { target = new URL(value, location.href); }
      catch (_) { return this.notify("终端输出了无效链接", true); }
      if (!["http:", "https:"].includes(target.protocol)) return this.notify("只允许打开 HTTP / HTTPS 链接", true);
      const result = await this.openDialog({
        title: "打开外部链接",
        message: target.href,
        details: ["链接来自容器终端输出，请确认来源可信后再打开。"],
        confirmText: "打开链接",
        tone: "primary"
      });
      if (!result) return;
      window.open(target.href, "_blank", "noopener,noreferrer");
    },
    async openTerminal() {
      if (!this.projectDetail) return;
      if (!this.permissions.canTerminal) { this.terminalError = "当前配置不允许进入容器终端"; return; }
      this.closeTerminal();
      this.terminalError = "";
      await nextTick();
      const container = document.getElementById("terminal-container");
      if (!container) return;
      const projectID = this.projectDetail.id;
      const containerName = this.projectDetail.containerName;
      try {
        const terminal = new Terminal({
          cursorBlink: true,
          fontSize: 13,
          fontFamily: "Menlo, Consolas, monospace",
          theme: { background: "#111111" },
          linkHandler: {
            activate: (event, text) => {
              event.preventDefault();
              this.openExternalLink(text);
            },
            hover: () => {},
            leave: () => {}
          }
        });
        const terminalFit = new FitAddon.FitAddon();
        terminal.loadAddon(terminalFit);
        terminal.open(container);
        terminalFit.fit();
        this.terminal = markRaw(terminal);
        this.terminalFit = markRaw(terminalFit);
        this.terminalDecoder = markRaw(new TextDecoder("utf-8"));
        const cols = terminal.cols || 120, rows = terminal.rows || 32;
        const protocol = location.protocol === "https:" ? "wss:" : "ws:";
        const ws = new WebSocket(`${protocol}//${location.host}/api/projects/${projectID}/terminal?cols=${cols}&rows=${rows}`);
        this.terminalSocket = markRaw(ws);
        ws.onopen = () => {
          if (this.terminal !== terminal || this.terminalSocket !== ws) {
            ws.close();
            return;
          }
          terminal.write(`\r\n已连接容器 ${containerName}\r\n`);
          terminal.onData(data => {
            if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "input", data: encodeText(data) }));
          });
          terminalFit.fit();
          ws.send(JSON.stringify({ type: "resize", cols: terminal.cols, rows: terminal.rows }));
        };
        ws.onmessage = event => {
          if (this.terminal !== terminal) return;
          try {
            const message = JSON.parse(event.data);
            if (message.type === "output") {
              if (!this.terminalDecoder) this.terminalDecoder = markRaw(new TextDecoder("utf-8"));
              terminal.write(this.terminalDecoder.decode(decodeBytes(message.data), { stream: true }));
            }
            if (message.type === "exit") {
              if (this.terminalDecoder) terminal.write(this.terminalDecoder.decode());
              const text = message.data ? decodeText(message.data) : "终端已关闭";
              terminal.write("\r\n" + text + "\r\n");
              this.terminalError = text;
            }
          } catch (err) {
            console.warn("parse terminal message failed", err);
          }
        };
        ws.onerror = () => {
          if (this.terminal === terminal) this.terminalError = "终端连接失败";
        };
        ws.onclose = () => {
          if (this.terminal === terminal) this.terminalError = this.terminalError || "终端连接已关闭";
        };
        const resize = () => {
          if (this.terminal !== terminal) return;
          try {
            terminalFit.fit();
            if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "resize", cols: terminal.cols, rows: terminal.rows }));
          } catch (err) {
            console.warn("resize terminal failed", err);
          }
        };
        window.addEventListener("resize", resize, { passive: true });
        terminal._opsResize = resize;
      } catch (err) { this.terminalError = err.message || "终端初始化失败"; }
    },
    closeTerminal() {
      if (this.terminalSocket) {
        try {
          this.terminalSocket.close();
        } catch (err) {
          console.warn("close terminal socket failed", err);
        }
        this.terminalSocket = null;
      }
      const terminal = this.terminal;
      if (terminal && terminal._opsResize) window.removeEventListener("resize", terminal._opsResize);
      if (terminal) {
        try {
          terminal.dispose();
        } catch (err) {
          console.warn("dispose terminal failed", err);
        }
      }
      this.terminal = null;
      this.terminalFit = null;
      this.terminalDecoder = null;
    },
    formatTime(value) {
      if (!value) return "-";
      if (String(value).startsWith("0001-01-01")) return "-";
      const date = new Date(value);
      if (isNaN(date.getTime())) return "-";
      if (date.getUTCFullYear() <= 1) return "-";
      return date.toLocaleString("zh-CN", { hour12: false });
    },
    formatShortTime(value) {
      if (!value) return "-";
      if (String(value).startsWith("0001-01-01")) return "-";
      const date = new Date(value);
      if (isNaN(date.getTime()) || date.getUTCFullYear() <= 1) return "-";
      const now = new Date();
      const pad = number => String(number).padStart(2, "0");
      const monthDay = pad(date.getMonth() + 1) + "-" + pad(date.getDate());
      const clock = pad(date.getHours()) + ":" + pad(date.getMinutes());
      return date.getFullYear() === now.getFullYear() ? monthDay + " " + clock : date.getFullYear() + "-" + monthDay;
    },
    runningForText(value) {
      const text = String(value || "").trim();
      if (!text) return "-";
      const rules = [
        [/^Less than a second ago$/i, "不足 1 秒"],
        [/^About a minute ago$/i, "约 1 分钟"],
        [/^About an hour ago$/i, "约 1 小时"],
        [/^(\d+) seconds? ago$/i, "$1 秒"],
        [/^(\d+) minutes? ago$/i, "$1 分钟"],
        [/^(\d+) hours? ago$/i, "$1 小时"],
        [/^(\d+) days? ago$/i, "$1 天"],
        [/^(\d+) weeks? ago$/i, "$1 周"],
        [/^(\d+) months? ago$/i, "$1 个月"],
        [/^(\d+) years? ago$/i, "$1 年"],
        [/^Up (.+)$/i, "$1"]
      ];
      for (const [pattern, replacement] of rules) {
        if (pattern.test(text)) return text.replace(pattern, replacement);
      }
      return text;
    },
    memoryUsedText(value) {
      const text = String(value || "").trim();
      if (!text) return "";
      return text.split("/")[0].trim();
    },
    durationSince(value) {
      if (!value) return "-";
      const start = new Date(value);
      if (isNaN(start.getTime()) || start.getUTCFullYear() <= 1) return "-";
      let seconds = Math.max(0, Math.floor((Date.now() - start.getTime()) / 1000));
      if (seconds < 60) return seconds + " 秒";
      const days = Math.floor(seconds / 86400);
      seconds -= days * 86400;
      const hours = Math.floor(seconds / 3600);
      seconds -= hours * 3600;
      const minutes = Math.floor(seconds / 60);
      const parts = [];
      if (days) parts.push(days + " 天");
      if (hours) parts.push(hours + " 小时");
      if (minutes && parts.length < 2) parts.push(minutes + " 分钟");
      return parts.length ? parts.join(" ") : "不足 1 分钟";
    },
    statusText(status) { return ({ running: "运行中", stopped: "已停止", error: "异常", missing: "缺失", conflict: "冲突", unknown: "未知" })[status] || status || "未知"; },
    containerStateText(state) { return ({ running: "运行中", exited: "已退出", created: "已创建", restarting: "重启中", paused: "已暂停", dead: "已终止", removing: "删除中" })[state] || state || "-"; },
    statusClass(status) { return ["running", "stopped", "error", "missing", "conflict", "unknown"].includes(status) ? status : "unknown"; },
    projectStatusType(status) { return ({ running: "success", stopped: "info", error: "danger", missing: "warning", conflict: "danger", unknown: "info" })[status] || "info"; },
    jobStatusType(status) { return ({ success: "success", failed: "danger", running: "primary", queued: "info", interrupted: "warning" })[status] || "info"; },
    jobStatusText(status) { return ({ queued: "排队中", running: "运行中", success: "成功", failed: "失败", interrupted: "已中断" })[status] || status || "未知"; },
    jobTypeText(type) { return ({ deploy: "部署", batch_start: "批量启动", batch_stop: "批量停止", batch_restart: "批量重启" })[type] || type || "-"; },
    auditResultType(result) { return ({ success: "success", failed: "danger", requested: "warning" })[result] || "info"; },
    auditResultText(result) { return ({ success: "成功", failed: "失败", requested: "已发起" })[result] || result || "-"; },
    roleText(role) { return ({ admin: "管理员", operator: "普通用户" })[role] || role || "-"; },
    modeText(mode) { return mode === "observed" ? "仅接管" : "可部署"; },
    runtimeText(value) { return ({ yii2: "Yii2", php: "通用 PHP", python: "Python", custom: "自定义" })[value] || value || "-"; },
    imageModeText(mode) { return ({ pull: "拉取", build: "构建", local: "本地" })[mode] || mode; },
    detailEnvEntries() {
      const project = this.detailProject || {};
      const secretKeys = project.secretEnvKeys || [];
      return Object.entries(project.envVars || {}).map(([key, value]) => ({
        key, value: value || "", secret: secretKeys.includes(key)
      }));
    },
    detailEnvValue(entry) {
      if (!entry) return "";
      return entry.secret ? "********" : (entry.value || "（空）");
    },
    detailResourceBaseText(base) {
      return ({ workspace: "工作区", code: "代码目录", host: "宿主绝对路径", volume: "命名卷" })[base] || base || "-";
    },
    detailPortText(port) {
      if (!port) return "-";
      const hostPort = port.hostPort === undefined ? port.host : port.hostPort;
      const containerPort = port.containerPort === undefined ? port.container : port.containerPort;
      const host = port.hostIp ? port.hostIp + ":" : "";
      return host + hostPort + " → " + containerPort + "/" + (port.protocol || "tcp");
    },
    driftText(value) {
      const text = String(value || "");
      if (!text) return "";
      if (text === "pending deploy") return "项目配置已更新，等待重新部署";
      if (text === "port drift") return "端口映射与项目配置不一致";
      if (text === "working_dir drift") return "容器工作目录与项目配置不一致";
      if (text === "restart policy drift") return "重启策略与项目配置不一致";
      if (text === "project version label is missing or invalid") return "容器版本标签缺失或无效";
      if (text === "container label does not match project") return "容器标签与项目不匹配";
      let match = text.match(/^image drift: (.+) != (.+)$/);
      if (match) return "镜像配置已变化：当前 " + match[1] + "，期望 " + match[2];
      match = text.match(/^environment drift: (.+)$/);
      if (match) return "环境变量 " + match[1] + " 与项目配置不一致";
      match = text.match(/^anonymous or undeclared volume at (.+)$/);
      if (match) return "存在未声明的挂载：" + match[1];
      match = text.match(/^mount drift at (.+)$/);
      if (match) return "挂载来源或目标变化：" + match[1];
      match = text.match(/^mount read-only drift at (.+)$/);
      if (match) return "挂载读写属性变化：" + match[1];
      match = text.match(/^unexpected mount at (.+)$/);
      if (match) return "存在额外挂载：" + match[1];
      return text;
    },
    detailManagedFileText(file) {
      if (!file) return "-";
      return (file.hasContent ? "已保存" : "新文件") + (file.size ? " · " + this.formatBytes(file.size) : "");
    },
    detailStartedAt() { return this.formatTime(this.projectDetail && this.projectDetail.startedAt); },
    detailRunningFor() {
      const project = this.projectDetail || {};
      return project.runningFor || this.durationSince(project.startedAt);
    }
  },
  template: `
  <div v-if="booting" class="loading">正在加载 Docker Ops...</div>
  <div v-else-if="!user" class="login-page">
    <div class="login-card">
      <div class="brand-mark">DO</div>
      <h1>Docker Ops</h1>
      <p>单机测试环境运维台</p>
      <el-alert v-if="loginError" :title="loginError" type="error" :closable="false" show-icon class="form-alert" />
      <form @submit.prevent="login">
        <div class="field"><label>用户名</label><el-input v-model.trim="loginForm.username" autocomplete="username" autofocus clearable /></div>
        <div class="field"><label>密码</label><el-input v-model="loginForm.password" type="password" autocomplete="current-password" /></div>
        <el-button class="login-submit" type="primary" native-type="submit" :loading="busy">{{ busy ? "登录中..." : "登录" }}</el-button>
      </form>
      <p class="hint login-note">仅允许内网 / VPN 访问。首次登录会要求修改初始密码。</p>
    </div>
  </div>
  <div v-else-if="user.mustChangePassword" class="login-page">
    <div class="login-card">
      <div class="brand-mark">DO</div>
      <h1>首次登录</h1>
      <p>请先修改临时密码，修改后需要重新登录。</p>
      <el-alert v-if="loginError" :title="loginError" type="error" :closable="false" show-icon class="form-alert" />
      <form @submit.prevent="changePassword">
        <div class="field"><label>当前密码</label><el-input v-model="passwordForm.currentPassword" type="password" autocomplete="current-password" /></div>
        <div class="field"><label>新密码</label><el-input v-model="passwordForm.newPassword" type="password" autocomplete="new-password" /><span class="hint">至少 12 字节，最多 72 字节。</span></div>
        <div class="field"><label>确认新密码</label><el-input v-model="passwordForm.confirmPassword" type="password" autocomplete="new-password" /></div>
        <el-button class="login-submit" type="primary" native-type="submit" :loading="busy">{{ busy ? "提交中..." : "修改密码" }}</el-button>
      </form>
    </div>
  </div>
  <div v-else class="shell">
    <aside class="sidebar">
      <div class="brand"><div class="brand-mark">DO</div><span>Docker Ops</span></div>
      <nav>
        <div class="nav-item" :class="{active: activePage==='projects'}" @click="switchPage('projects')"><span class="nav-icon">▦</span>项目</div>
        <div class="nav-item" :class="{active: activePage==='jobs'}" @click="switchPage('jobs')"><span class="nav-icon">☷</span>任务</div>
        <div v-if="isAdmin" class="nav-item" :class="{active: activePage==='users'}" @click="switchPage('users')"><span class="nav-icon">◉</span>用户</div>
        <div v-if="isAdmin" class="nav-item" :class="{active: activePage==='audit'}" @click="switchPage('audit')"><span class="nav-icon">≡</span>审计</div>
        <div class="nav-item" :class="{active: activePage==='system'}" @click="switchPage('system')"><span class="nav-icon">◌</span>主机</div>
      </nav>
      <div class="sidebar-footer">Docker CLI · MySQL · {{ roleText(user.role) }}</div>
    </aside>
    <main class="main">
      <header class="topbar">
        <h2>{{ pageTitle }}</h2>
        <div class="user-area">
          <span>{{ user.username }}</span>
          <span class="avatar">{{ user.username.slice(0,1).toUpperCase() }}</span>
          <el-button size="small" @click="logout">退出</el-button>
        </div>
      </header>
      <div class="content">
        <section v-if="activePage==='projects'">
          <div class="page-head">
            <div><h1>项目运维</h1><p>管理本机 Docker 项目、日志、终端和更新部署。</p></div>
            <div class="btn-group" v-if="isAdmin"><el-button type="primary" @click="openCreate">＋ 新建项目</el-button><el-button @click="openDiscover">扫描纳管</el-button></div>
          </div>
          <div class="metric-grid">
            <div class="metric-card"><div class="caption">项目总数</div><div class="value">{{ projectSummaryTotal }}</div><div class="sub">{{ filters.status ? '搜索结果 ' + projectPage.total + ' 个符合当前状态' : '当前搜索 / 环境结果' }}</div></div>
            <div class="metric-card"><div class="caption">运行中</div><div class="value metric-ok">{{ runningCount }}</div><div class="sub">当前筛选</div></div>
            <div class="metric-card"><div class="caption">需要关注</div><div class="value metric-warning">{{ errorCount }}</div><div class="sub">异常 / 缺失 / 冲突</div></div>
            <div class="metric-card"><div class="caption">主机负载</div><div class="value">{{ system && system.host ? (system.host.load1 || 0).toFixed(2) : '-' }}</div><div class="sub" v-if="system && system.host">CPU {{ (system.host.cpuPerc || 0).toFixed(1) }}% · 内存 {{ (system.host.memPerc || 0).toFixed(1) }}%</div></div>
          </div>
          <div class="panel">
            <div class="panel-head">
              <div class="filters">
                <el-input v-model="filters.q" class="filter-input" placeholder="搜索项目 / 容器名" clearable @keyup.enter="filterProjects" @clear="filterProjects" />
                <el-select v-model="filters.status" class="ui-select filter-select" placeholder="全部状态" aria-label="状态筛选" @change="filterProjects"><el-option label="全部状态" value=""/><el-option label="运行中" value="running"/><el-option label="已停止" value="stopped"/><el-option label="异常" value="error"/><el-option label="缺失" value="missing"/><el-option label="冲突" value="conflict"/></el-select>
                <el-input v-model="filters.env" class="filter-input filter-env" placeholder="环境，如 dev" clearable @keyup.enter="filterProjects" @clear="filterProjects" />
                <el-button @click="filterProjects">刷新</el-button>
              </div>
              <div class="btn-group" v-if="selectedIds.length">
                <span class="muted small-text">已选 {{ selectedIds.length }} 个</span>
                <el-button size="small" @click="batch('start')">批量启动</el-button>
                <el-button size="small" @click="batch('stop')">批量停止</el-button>
                <el-button size="small" @click="batch('restart')">批量重启</el-button>
              </div>
            </div>
            <el-table :data="projects" v-loading="projectsLoading" row-key="id" class="ops-table project-table" :empty-text="projectsLoading ? '正在读取项目...' : '还没有项目。管理员可以新建项目或从主机扫描纳管。'" @row-click="openDetail">
              <el-table-column width="42" align="center">
                <template #header><el-checkbox :model-value="allSelectedOnPage" :indeterminate="pageSelectionIndeterminate" aria-label="全选当前页" @change="toggleAllOnPage" /></template>
                <template #default="{ row }"><div @click.stop><el-checkbox :model-value="isSelected(row.id)" :aria-label="'选择项目 ' + row.name" @change="toggleSelect(row.id, $event)" /></div></template>
              </el-table-column>
              <el-table-column label="项目" min-width="218"><template #default="{ row }"><strong>{{ row.name }}</strong><div class="muted small-text mono">{{ row.containerName }} · {{ row.env }} · {{ modeText(row.mode) }}</div></template></el-table-column>
              <el-table-column label="状态" min-width="106"><template #default="{ row }"><el-tag :type="projectStatusType(row.status)" effect="light" round>{{ statusText(row.status) }}</el-tag><span v-if="row.busy" class="badge status-busy">操作中</span><div v-if="row.drift && row.drift.length" class="hint table-ellipsis">{{ driftText(row.drift[0]) }}</div></template></el-table-column>
              <el-table-column label="镜像 / 版本" min-width="152"><template #default="{ row }"><el-tooltip :content="row.image" placement="top" :show-after="300"><span class="mono small-text table-ellipsis">{{ row.image }}</span></el-tooltip><div class="muted">{{ imageModeText(row.imageMode) }}</div></template></el-table-column>
              <el-table-column label="端口" min-width="92"><template #default="{ row }"><span class="small-text table-nowrap">{{ (row.ports || []).map(p => p.hostPort + '→' + p.containerPort).join(', ') || '-' }}</span></template></el-table-column>
              <el-table-column label="CPU / 内存" min-width="132"><template #default="{ row }"><span class="small-text">{{ row.cpuPerc || '-' }}</span><el-tooltip :content="row.memUsage || ''" placement="top" :show-after="300"><div class="muted table-nowrap">{{ memoryUsedText(row.memUsage) }}</div></el-tooltip></template></el-table-column>
              <el-table-column label="运行时长" min-width="96"><template #default="{ row }"><span class="small-text table-nowrap">{{ runningForText(row.runningFor) }}</span></template></el-table-column>
              <el-table-column label="更新时间" min-width="124"><template #default="{ row }"><el-tooltip :content="formatTime(row.updatedAt)" placement="top" :show-after="300"><span class="small-text muted table-nowrap">{{ formatShortTime(row.updatedAt) }}</span></el-tooltip></template></el-table-column>
              <el-table-column label="操作" width="120" fixed="right"><template #default="{ row }"><div class="table-actions" @click.stop><el-button link type="primary" @click.stop="openDetail(row)">详情</el-button><el-dropdown trigger="click" placement="bottom-end" @command="command => projectRowCommand(command, row)"><el-button link class="table-more">更多 ▾</el-button><template #dropdown><el-dropdown-menu><el-dropdown-item v-if="isAdmin" command="copy">复制配置</el-dropdown-item><el-dropdown-item v-if="row.status!=='running'" command="start" :disabled="row.busy">启动</el-dropdown-item><el-dropdown-item v-else command="stop" :disabled="row.busy">停止</el-dropdown-item><el-dropdown-item command="restart" :disabled="row.busy">重启</el-dropdown-item><el-dropdown-item v-if="row.mode!=='observed' && permissions.canDeploy" command="deploy" :disabled="row.busy">更新部署</el-dropdown-item></el-dropdown-menu></template></el-dropdown></div></template></el-table-column>
            </el-table>
            <div class="pagination"><el-pagination background layout="total, prev, pager, next" :total="projectPage.total" :page-size="projectPage.pageSize" :current-page="projectPage.page" @current-change="goProjectPage" /></div>
          </div>
        </section>

        <section v-if="activePage==='jobs'">
          <div class="page-head"><div><h1>任务记录</h1><p>部署、批量操作和日志持久化记录。</p></div><el-button :loading="jobsLoading" @click="loadJobs">刷新</el-button></div>
          <div class="panel"><el-table :data="jobs" row-key="id" class="ops-table" empty-text="暂无任务" @row-click="openJob">
            <el-table-column label="任务" min-width="125"><template #default="{ row }"><span class="mono">#{{ row.id }}</span><div class="muted small-text">{{ row.summary }}</div></template></el-table-column>
            <el-table-column prop="projectName" label="项目" min-width="140" />
            <el-table-column label="类型" min-width="110"><template #default="{ row }">{{ jobTypeText(row.type) }}</template></el-table-column>
            <el-table-column label="状态" min-width="105"><template #default="{ row }"><el-tag :type="jobStatusType(row.status)" effect="light" round>{{ jobStatusText(row.status) }}</el-tag></template></el-table-column>
            <el-table-column prop="operatorUsername" label="操作人" min-width="120" />
            <el-table-column label="创建时间" min-width="160"><template #default="{ row }"><span class="small-text muted">{{ formatTime(row.queuedAt) }}</span></template></el-table-column>
            <el-table-column label="操作" width="110" fixed="right"><template #default="{ row }"><el-button link type="primary" @click.stop="openJob(row)">查看日志</el-button></template></el-table-column>
          </el-table><div class="pagination"><el-pagination background layout="total, prev, pager, next" :total="jobPage.total" :page-size="jobPage.pageSize" :current-page="jobPage.page" @current-change="goJobPage" /></div></div>
        </section>

        <section v-if="activePage==='users' && isAdmin">
          <div class="page-head"><div><h1>用户管理</h1><p>只有一个管理员；普通用户可启停、部署（按配置）、查看日志和进入终端。</p></div><el-button type="primary" @click="openCreateUser">＋ 新建用户</el-button></div>
          <div class="panel"><el-table :data="users" row-key="id" class="ops-table" empty-text="暂无用户">
            <el-table-column label="用户名" min-width="150"><template #default="{ row }"><strong>{{ row.username }}</strong></template></el-table-column>
            <el-table-column label="角色" min-width="100"><template #default="{ row }">{{ roleText(row.role) }}</template></el-table-column>
            <el-table-column label="状态" min-width="100"><template #default="{ row }"><el-tag :type="row.disabled ? 'info' : 'success'" effect="light" round>{{ row.disabled ? '已禁用' : '正常' }}</el-tag></template></el-table-column>
            <el-table-column label="首次改密" min-width="100"><template #default="{ row }">{{ row.mustChangePassword ? '待修改' : '已修改' }}</template></el-table-column>
            <el-table-column label="最后登录" min-width="190"><template #default="{ row }"><span class="small-text muted">{{ formatTime(row.lastLoginAt) }}</span><div class="small-text muted mono">{{ row.lastLoginIp }}</div></template></el-table-column>
            <el-table-column label="操作" width="180" fixed="right"><template #default="{ row }"><div class="btn-group table-actions"><el-button link v-if="row.role!=='admin'" @click="toggleUser(row)">{{ row.disabled ? '启用' : '禁用' }}</el-button><el-button link type="primary" v-if="row.role!=='admin'" @click="resetUserPassword(row)">重置密码</el-button></div></template></el-table-column>
          </el-table></div>
        </section>

        <section v-if="activePage==='audit' && isAdmin">
          <div class="page-head"><div><h1>操作审计</h1><p>登录、项目变更、部署和终端的操作记录。</p></div><el-button @click="loadAudit">刷新</el-button></div>
          <div class="panel"><div class="panel-head"><div class="filters"><el-input v-model="auditFilters.action" class="filter-input" placeholder="action，如 project.deploy" clearable @keyup.enter="goAuditPage(1)" @clear="goAuditPage(1)" /><el-select v-model="auditFilters.result" class="ui-select filter-select" placeholder="全部结果" aria-label="结果筛选" @change="goAuditPage(1)"><el-option label="全部结果" value=""/><el-option label="成功" value="success"/><el-option label="失败" value="failed"/><el-option label="已发起" value="requested"/></el-select><el-button size="small" @click="goAuditPage(1)">筛选</el-button></div></div><el-table :data="audit" row-key="id" class="ops-table" empty-text="暂无审计记录">
            <el-table-column label="时间" min-width="165"><template #default="{ row }"><span class="small-text muted">{{ formatTime(row.createdAt) }}</span></template></el-table-column>
            <el-table-column label="操作人 / IP" min-width="150"><template #default="{ row }">{{ row.operatorUsername || '-' }}<div class="muted small-text mono">{{ row.operatorIp }}</div></template></el-table-column>
            <el-table-column label="动作" min-width="150"><template #default="{ row }"><span class="mono small-text">{{ row.action }}</span></template></el-table-column>
            <el-table-column label="结果" min-width="105"><template #default="{ row }"><el-tag :type="auditResultType(row.result)" effect="light" round>{{ auditResultText(row.result) }}</el-tag></template></el-table-column>
            <el-table-column prop="projectName" label="项目" min-width="140" />
            <el-table-column label="详情" min-width="260"><template #default="{ row }"><span class="audit-detail small-text">{{ row.detail }}</span></template></el-table-column>
          </el-table><div class="pagination"><el-pagination background layout="total, prev, pager, next" :total="auditPage.total" :page-size="auditPage.pageSize" :current-page="auditPage.page" @current-change="goAuditPage" /></div></div>
        </section>

        <section v-if="activePage==='system'">
          <div class="page-head"><div><h1>主机状态</h1><p>指标来自本机 /proc、statfs 和 Docker CLI；页面隐藏时暂停轮询。</p></div><el-button @click="loadSystem">刷新</el-button></div>
          <el-alert v-if="systemError" :title="systemError" type="error" :closable="false" show-icon class="form-alert" />
          <div class="metric-grid" v-if="system">
            <div class="metric-card"><div class="caption">CPU</div><div class="value">{{ (system.host && system.host.cpuPerc || 0).toFixed(1) }}%</div><div class="sub">负载 {{ (system.host && system.host.load1 || 0).toFixed(2) }} / {{ (system.host && system.host.load5 || 0).toFixed(2) }} / {{ (system.host && system.host.load15 || 0).toFixed(2) }}</div></div>
            <div class="metric-card"><div class="caption">内存</div><div class="value">{{ (system.host && system.host.memPerc || 0).toFixed(1) }}%</div><div class="sub">{{ system.host ? (system.host.memUsed/1024/1024/1024).toFixed(1) + ' GiB / ' + (system.host.memTotal/1024/1024/1024).toFixed(1) + ' GiB' : '-' }}</div></div>
            <div class="metric-card"><div class="caption">Docker</div><div class="value mono">{{ system.docker && system.docker.version || '不可用' }}</div><div class="sub" :class="{muted: !(system.docker && system.docker.error)}">{{ system.docker && system.docker.error || 'daemon 已连接' }}</div></div>
            <div class="metric-card"><div class="caption">容器</div><div class="value">{{ system.hostRunningCount || 0 }} <span class="metric-unit">运行中</span></div><div class="sub">平台项目容器 {{ system.projectRunningCount || 0 }} / 项目 {{ system.projectCount || 0 }} 个</div></div>
          </div>
          <div class="panel panel-spaced"><div class="panel-head"><strong>磁盘</strong></div><el-table :data="(system && system.disks) || []" row-key="path" class="ops-table" empty-text="未配置可读磁盘路径">
            <el-table-column label="路径" min-width="260"><template #default="{ row }"><span class="mono">{{ row.path }}</span></template></el-table-column>
            <el-table-column label="总量" min-width="120"><template #default="{ row }">{{ (row.total/1024/1024/1024).toFixed(1) }} GiB</template></el-table-column>
            <el-table-column label="可用" min-width="120"><template #default="{ row }">{{ (row.free/1024/1024/1024).toFixed(1) }} GiB</template></el-table-column>
            <el-table-column label="使用率" min-width="120"><template #default="{ row }">{{ row.percent.toFixed(1) }}%</template></el-table-column>
          </el-table></div>
          <div class="panel panel-spaced"><div class="panel-head"><strong>从容器纳管</strong><span class="hint">扫描 Docker 容器后，由管理员确认目录和模式；compose 容器建议使用“仅接管”。</span></div><div class="panel-body"><el-button type="primary" @click="openDiscover">发现容器</el-button><span class="hint panel-note">已支持容器扫描、目录建议和“仅接管/可部署”纳管。</span></div></div>
        </section>
      </div>
    </main>

    <el-drawer v-model="detailDrawerOpen" class="ops-drawer" size="min(860px, 96vw)" destroy-on-close>
      <template #header>
        <div class="drawer-head"><div><h3>{{ projectDetail && projectDetail.name }}</h3><div class="muted small-text mono">{{ projectDetail && projectDetail.containerName }} · {{ projectDetail && projectDetail.image }}</div></div></div>
        <div class="drawer-tabs">
          <el-tabs v-model="detailTab" @tab-change="setDetailTab">
            <el-tab-pane label="概览" name="overview" />
            <el-tab-pane label="配置" name="config" />
            <el-tab-pane label="日志" name="logs" />
            <el-tab-pane label="终端" name="terminal" />
          </el-tabs>
        </div>
      </template>
      <div v-if="projectDetail" class="drawer-body">
        <div v-if="detailTab==='overview'">
          <div class="btn-group detail-actions"><el-tag :type="projectStatusType(projectDetail.status)" effect="light" round>{{ statusText(projectDetail.status) }}</el-tag><el-tag type="info" effect="plain">{{ modeText(projectDetail.mode) }}</el-tag><el-tag type="info" effect="plain">{{ runtimeText(projectDetail.runtime) }}</el-tag><el-tag v-if="detailLoading" type="primary" effect="plain">读取完整状态中</el-tag><el-tag v-if="projectDetail.busy" type="warning" effect="plain">操作中 Job #{{ projectDetail.activeJobId }}</el-tag><el-button size="small" :disabled="detailLoading" @click="refreshDetail(projectDetail.id)">刷新</el-button></div>
          <div class="split"><div class="panel"><div class="panel-head"><strong>容器</strong></div><div class="panel-body"><div class="kv"><div class="k">镜像</div><div class="v mono">{{ projectDetail.image }}</div><div class="k">镜像来源</div><div class="v">{{ imageModeText(projectDetail.imageMode) }}</div><div class="k">容器 ID</div><div class="v mono">{{ projectDetail.containerId || '-' }}</div><div class="k">启动时间</div><div class="v">{{ detailStartedAt() }}</div><div class="k">运行时长</div><div class="v">{{ detailRunningFor() }}</div><div class="k">重启次数</div><div class="v">{{ projectDetail.restartCount }}</div><div class="k">健康</div><div class="v">{{ projectDetail.health || '-' }}</div><div class="k">端口</div><div class="v">{{ (projectDetail.ports || []).map(p => detailPortText(p)).join(', ') || '-' }}</div></div></div></div><div class="panel"><div class="panel-head"><strong>规格漂移</strong></div><div class="panel-body"><template v-if="projectDetail.drift && projectDetail.drift.length"><div v-for="item in projectDetail.drift" :key="item" class="hint">• {{ driftText(item) }}</div></template><div v-else class="hint">没有检测到漂移</div><el-alert v-if="projectDetail.error" :title="projectDetail.error" type="error" :closable="false" show-icon class="detail-error" /></div></div></div>
          <div class="section-title">操作</div><div class="btn-group"><el-button v-if="projectDetail.status!=='running'" @click="projectAction(projectDetail,'start')">启动</el-button><el-button type="danger" plain v-else @click="projectAction(projectDetail,'stop')">停止</el-button><el-button @click="projectAction(projectDetail,'restart')">重启</el-button><el-button type="primary" v-if="projectDetail.mode!=='observed' && permissions.canDeploy" @click="deployProject(projectDetail)">更新部署</el-button><el-button v-if="isAdmin" @click="openEdit(projectDetail)">编辑</el-button><el-button v-if="isAdmin" @click="openCopy(projectDetail)">复制配置</el-button><el-button type="danger" plain v-if="isAdmin" @click="removeProject(projectDetail)">删除项目</el-button></div> <div v-if="projectDetail.mode==='observed'" class="hint observed-note">仅接管的项目不能重建、更新部署或删除容器；可查看、启停、重启、日志和终端。</div>
        </div>
        <div v-if="detailTab==='config'">
          <div v-if="detailLoading" class="detail-loading"><span class="loading-dot"></span>正在读取完整配置...</div>
          <el-empty v-else-if="!detailProject" description="未读取到完整配置，请刷新详情" :image-size="72" />
          <div v-else class="detail-config">
            <section class="config-block">
              <div class="config-block-head"><div><h4>基本信息</h4><p>项目在平台中的标识和当前版本。</p></div><el-tag type="info" effect="plain">v{{ detailProject.version }}</el-tag></div>
              <div class="config-grid">
                <div class="config-item"><span>项目名称</span><strong>{{ detailProject.name }}</strong></div>
                <div class="config-item"><span>容器名</span><strong class="mono">{{ detailProject.containerName }}</strong></div>
                <div class="config-item"><span>环境</span><strong>{{ detailProject.env }}</strong></div>
                <div class="config-item"><span>模式</span><strong>{{ modeText(detailProject.mode) }}</strong></div>
                <div class="config-item"><span>类型标记</span><strong>{{ runtimeText(detailProject.runtime) }}</strong></div>
                <div class="config-item"><span>重启策略</span><strong>{{ detailProject.restartPolicy }}</strong></div>
                <div class="config-item"><span>创建时间</span><strong>{{ formatTime(detailProject.createdAt) }}</strong></div>
                <div class="config-item"><span>更新时间</span><strong>{{ formatTime(detailProject.updatedAt) }}</strong></div>
              </div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>镜像与代码</h4><p>镜像来源、构建参数和容器目录。</p></div><el-tag effect="plain">{{ imageModeText(detailProject.imageMode) }}</el-tag></div>
              <div class="config-grid">
                <div class="config-item"><span>镜像仓库 / 名称</span><strong class="mono">{{ detailProject.imageRepo || '-' }}</strong></div>
                <div class="config-item"><span>镜像 tag</span><strong class="mono">{{ detailProject.imageTag || '-' }}</strong></div>
                <div class="config-item"><span>构建上下文</span><strong class="mono">{{ detailProject.buildContext || '-' }}</strong></div>
                <div class="config-item"><span>Dockerfile</span><strong class="mono">{{ detailProject.dockerfile || '-' }}</strong></div>
                <div class="config-item"><span>工作区目录</span><strong class="mono">{{ detailProject.workspacePath || '未配置（纯镜像）' }}</strong></div>
                <div class="config-item"><span>代码子目录</span><strong class="mono">{{ detailProject.codePath || '.' }}</strong></div>
                <div class="config-item"><span>容器工作目录</span><strong class="mono">{{ detailProject.workingDir || '镜像默认值' }}</strong></div>
              </div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>Git 同步</h4><p>只有启用 Git 时，部署前才会拉取代码。</p></div><el-tag :type="detailProject.gitEnabled ? 'success' : 'info'" effect="plain">{{ detailProject.gitEnabled ? '已启用' : '未启用' }}</el-tag></div>
              <div v-if="detailProject.gitEnabled" class="config-grid">
                <div class="config-item config-span-2"><span>Git URL</span><strong class="mono">{{ detailProject.gitUrl || '-' }}</strong></div>
                <div class="config-item"><span>Remote</span><strong class="mono">{{ detailProject.gitRemote || '-' }}</strong></div>
                <div class="config-item"><span>Branch</span><strong class="mono">{{ detailProject.gitBranch || '-' }}</strong></div>
                <div class="config-item"><span>子模块</span><strong>{{ detailProject.gitSubmodules ? '递归更新' : '不更新' }}</strong></div>
              </div>
              <div v-else class="config-empty">平台不会拉取代码，直接使用现有目录或镜像内代码。</div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>端口映射</h4><p>宿主机地址和容器端口。</p></div><el-tag effect="plain">{{ (detailProject.ports || []).length }} 条</el-tag></div>
              <div v-if="(detailProject.ports || []).length" class="config-list">
                <div v-for="(port, index) in detailProject.ports" :key="index" class="config-row">
                  <span class="mono">{{ detailPortText(port) }}</span><span class="hint">{{ port.hostIp || '所有地址' }}</span>
                </div>
              </div>
              <div v-else class="config-empty">未配置端口映射。</div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>环境变量</h4><p>敏感值只显示掩码；真实值只在管理员编辑时加载。</p></div><el-tag effect="plain">{{ detailEnvEntries().length }} 个</el-tag></div>
              <div v-if="detailEnvEntries().length" class="config-list">
                <div v-for="entry in detailEnvEntries()" :key="entry.key" class="config-row env-config-row">
                  <code>{{ entry.key }}</code>
                  <span class="env-value" :class="{ masked: entry.secret }">{{ detailEnvValue(entry) }}</span>
                  <el-tag v-if="entry.secret" size="small" type="warning" effect="plain">敏感</el-tag>
                </div>
              </div>
              <div v-else class="config-empty">未配置环境变量。</div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>挂载</h4><p>挂载只引用来源，不负责创建文件或目录。</p></div><el-tag effect="plain">{{ (detailProject.volumes || []).length }} 条</el-tag></div>
              <div v-if="(detailProject.volumes || []).length" class="config-list">
                <div v-for="(volume, index) in detailProject.volumes" :key="index" class="config-row config-row-wrap">
                  <div><el-tag size="small" effect="plain">{{ detailResourceBaseText(volume.sourceType) }}</el-tag><span class="mono config-source">{{ volume.source }}</span></div>
                  <div class="config-target">→ <span class="mono">{{ volume.target }}</span><el-tag v-if="volume.readOnly" size="small" type="info" effect="plain">只读</el-tag></div>
                </div>
              </div>
              <div v-else class="config-empty">未配置挂载。</div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>准备目录</h4><p>部署前创建目录并应用权限；递归会跳过 .git 和符号链接。</p></div><el-tag effect="plain">{{ (detailProject.prepareDirs || []).length }} 条</el-tag></div>
              <div v-if="(detailProject.prepareDirs || []).length" class="config-list">
                <div v-for="(dir, index) in detailProject.prepareDirs" :key="index" class="config-row config-row-wrap">
                  <div><el-tag size="small" effect="plain">{{ detailResourceBaseText(dir.base) }}</el-tag><span class="mono config-source">{{ dir.path }}</span></div>
                  <div class="config-meta"><span>目录 {{ dir.mode || '0775' }}</span><span v-if="dir.recursive">递归：目录 {{ dir.dirMode || dir.mode || '0775' }} / 文件 {{ dir.fileMode || '0644' }}</span><span v-else>不递归</span></div>
                </div>
              </div>
              <div v-else class="config-empty">未配置准备目录。</div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>托管文件</h4><p>只显示元数据，完整内容保存在管理员编辑表单中。</p></div><el-tag effect="plain">{{ (detailProject.managedFiles || []).length }} 个</el-tag></div>
              <div v-if="(detailProject.managedFiles || []).length" class="config-list">
                <div v-for="(file, index) in detailProject.managedFiles" :key="index" class="config-row config-row-wrap">
                  <div><el-tag size="small" effect="plain">{{ detailResourceBaseText(file.base) }}</el-tag><span class="mono config-source">{{ file.path }}</span></div>
                  <div class="config-meta"><span>权限 {{ file.mode || '0644' }}</span><span>{{ detailManagedFileText(file) }}</span></div>
                </div>
              </div>
              <div v-else class="config-empty">未配置托管文件。</div>
            </section>

            <section class="config-block">
              <div class="config-block-head"><div><h4>备注</h4><p>只给平台使用者看，不参与部署。</p></div></div>
              <div class="config-note">{{ detailProject.notes || '暂无备注' }}</div>
            </section>
          </div>
        </div>
        <div v-if="detailTab==='logs'"><div class="btn-group detail-toolbar"><el-button size="small" @click="loadDetailLogs">刷新</el-button><span class="hint">只显示最近 500 行，不自动脱敏应用自身输出。</span></div><pre class="log-view">{{ detailLogs || (detailBusy ? '读取中...' : '暂无日志') }}</pre></div>
        <div v-if="detailTab==='terminal'"><el-alert v-if="terminalError" :title="terminalError" type="error" :closable="false" show-icon class="form-alert" /><div id="terminal-container" class="terminal-wrap"></div><div class="hint terminal-note">终端固定使用容器内 /bin/bash 或 /bin/sh；空闲超时和会话数由服务端配置控制。</div></div>
      </div>
    </el-drawer>

    <modal-shell v-if="projectModal" :modal-class="['wide', 'project-modal', {'hide-hints': !showFieldHints}]" @close="closeProjectModal">
      <template #head>
        <div class="modal-title-group"><h3>{{ projectForm.id ? '编辑项目' : (projectCopyFrom ? '复制项目' : '新建项目') }}</h3><el-button size="small" @click="helpModal=true">配置说明</el-button></div>
      </template>
        <el-alert v-if="projectModalError" :title="projectModalError" type="error" :closable="false" show-icon class="form-alert" />
        <div v-if="projectCopyFrom" class="copy-banner"><strong>已复制「{{ projectCopyFrom }}」的配置</strong><span>项目名、容器名和宿主端口已调整为不冲突的候选值；托管文件内容已一并带入。宿主绝对路径和命名卷不会自动改名，保存前请确认不会与源项目共用。</span><span v-for="warning in projectCopyWarnings" :key="warning" class="copy-warning">{{ warning }}</span></div>
        <div class="form-intro">
          <div><strong>{{ projectForm.id ? '按顺序核对当前配置' : (projectCopyFrom ? '核对复制后的配置' : '第一次配置建议按顺序填写') }}</strong><div class="hint">按 1 基本信息 → 2 代码来源 → 3 运行镜像 → 4 端口 → 5 环境变量 → 6 挂载 → 7 文件与目录 → 8 备注预览 填写。Git 项目在代码来源启用同步；纯镜像项目工作区留空。保存只写配置，不会创建容器。</div></div>
          <el-checkbox v-model="showFieldHints" class="intro-checkbox" title="关闭后只保留字段名和输入框">显示字段说明</el-checkbox>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">1</span><div><h4>基本信息</h4><p>项目名称、容器名、环境和模式。</p></div></div>
          <div class="form-grid">
            <div class="field"><label>项目名称 <span class="req">*</span></label><el-input v-model="projectForm.name" clearable /><span class="hint field-hint">平台内显示名，可重复；建议“业务-环境”。</span></div>
            <div class="field"><label>容器名 <span class="req">*</span></label><el-input v-model="projectForm.containerName" placeholder="my-project-dev" :disabled="!!projectForm.id" /><span class="hint field-hint">Docker 实际容器名，全局唯一；保存后不可修改。</span></div>
            <div class="field"><label>环境</label><el-input v-model="projectForm.env" placeholder="dev / test / prod" clearable /><span class="hint field-hint">用于筛选，如 dev/test/prod。</span></div>
            <div class="field"><label>模式</label><el-select v-model="projectForm.mode" class="ui-select"><el-option label="可部署（平台创建和重建容器）" value="managed"/><el-option label="仅接管（只管理已有容器）" value="observed"/></el-select><span class="hint field-hint">可部署=平台创建/重建；仅接管=只管理已有容器。</span></div>
          </div>
        </div>

        <div class="form-section">
          <div class="form-section-head">
            <span class="form-step">2</span>
            <div><h4>代码来源</h4><p>Git 项目填写工作区、代码目录并启用同步；纯镜像项目工作区留空。</p></div>
            <el-checkbox v-model="projectForm.gitEnabled" class="section-toggle">启用 Git</el-checkbox>
          </div>
          <div class="form-grid">
            <div class="field span-2"><label>工作区目录（宿主机绝对路径）</label><el-input v-model="projectForm.workspacePath" placeholder="/srv/apps/my-project" clearable /><span class="hint field-hint">项目工作区，必须位于 OPS_PROJECTS_ROOTS 下；工作区/代码目录资源以它为根。纯镜像项目可留空。</span></div>
            <div class="field span-2"><label>代码子目录（相对工作区）</label><el-input v-model="projectForm.codePath" placeholder="." clearable /><span class="hint field-hint">Git 检出到这里，默认 . 表示工作区就是代码目录；例如 src、app。挂载来源选“代码目录”时以它为根。</span></div>
          </div>
          <div v-if="projectForm.gitEnabled">
            <div class="form-subhead"><h5>Git 同步</h5><p>部署前拉取指定分支到“工作区/代码子目录”。</p></div>
            <div class="form-grid">
            <div class="field span-2"><label>Git URL <span class="req">*</span></label><el-input v-model="projectForm.gitUrl" placeholder="git@gitlab.example.com:group/repo.git" clearable /><span class="hint field-hint">完整 clone 地址；SSH 方式需要服务器已配置仓库 key。</span></div>
            <div class="field"><label>Remote</label><el-input v-model="projectForm.gitRemote" clearable /><span class="hint field-hint">通常保持 origin。</span></div>
            <div class="field"><label>Branch <span class="req">*</span></label><el-input v-model="projectForm.gitBranch" clearable /><span class="hint field-hint">填分支名，如 dev/main；不要带 origin/。</span></div>
            <div class="field span-2"><label>Git 子模块</label><el-checkbox v-model="projectForm.gitSubmodules">递归更新 submodule</el-checkbox><span class="hint field-hint">仓库有子模块时开启，没有可关闭。</span></div>
            </div>
          </div>
          <div v-else class="empty-inline">未启用 Git：平台不拉取代码，直接使用现有目录或镜像内代码。</div>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">3</span><div><h4>运行镜像</h4><p>按项目实际镜像、端口和挂载填写；平台不会按语言或框架自动猜测配置。</p></div></div>
          <div class="form-grid image-options-grid">
            <div class="field"><label>重启策略</label><el-select v-model="projectForm.restartPolicy" class="ui-select"><el-option label="always（自动拉起）" value="always"/><el-option label="unless-stopped（手动停止后不拉起）" value="unless-stopped"/><el-option label="on-failure（失败自动重启）" value="on-failure"/><el-option label="on-failure:5（失败最多 5 次）" value="on-failure:5"/><el-option label="no（不自动重启）" value="no"/></el-select><span class="hint field-hint">不确定时用 always；测试环境不想自动重启可改 no。</span></div>
            <div class="field"><label>容器工作目录</label><el-input v-model="projectForm.workingDir" placeholder="/application" clearable /><span class="hint field-hint">容器内绝对路径；Yii 常见 /application，Python 常见 /app；留空用镜像默认。</span></div>
          </div>
          <el-collapse class="advanced-box">
            <el-collapse-item title="高级：项目类型标记（runtime key）" name="runtime">
              <div class="field"><label>项目类型标记</label><el-select v-model="projectForm.runtime" class="ui-select"><el-option label="Yii2" value="yii2"/><el-option label="通用 PHP" value="php"/><el-option label="Python" value="python"/><el-option label="自定义" value="custom"/></el-select><span class="hint field-hint">只用于展示，不会自动创建 runtime 目录、挂载或配置文件。</span></div>
            </el-collapse-item>
          </el-collapse>
          <div class="form-subhead"><h5>镜像</h5><p>选择拉取、构建或使用本机已有镜像。</p></div>
          <div class="form-grid">
            <div class="field"><label>镜像来源</label><el-select v-model="projectForm.imageMode" class="ui-select"><el-option label="pull 拉取仓库镜像" value="pull"/><el-option label="build 用 Dockerfile 构建" value="build"/><el-option label="local 使用本机已有镜像" value="local"/></el-select><span class="hint field-hint">普通部署用 pull；代码里有 Dockerfile 用 build；本机已打好镜像用 local。</span></div>
            <div class="field"><label>镜像版本（tag）</label><el-input v-model="projectForm.imageTag" placeholder="latest" clearable /><span class="hint field-hint">pull/build 的版本号；local 通常留空。</span></div>
            <div class="field span-2"><label>镜像仓库 / 名称 <span class="req">*</span></label><el-input v-model="projectForm.imageRepo" placeholder="registry.example.com/group/app" clearable /><span class="hint field-hint">pull/build 填不含 tag 的镜像名；local 可填 repo:tag 或镜像 ID。镜像名已带 tag 或 digest 时以镜像名为准。</span></div>
            <div v-if="projectForm.imageMode==='build'" class="field"><label>构建上下文（相对代码目录）</label><el-input v-model="projectForm.buildContext" placeholder="." clearable /><span class="hint field-hint">仅 build 模式；. 表示代码目录根。</span></div>
            <div v-if="projectForm.imageMode==='build'" class="field"><label>Dockerfile（相对构建上下文）</label><el-input v-model="projectForm.dockerfile" placeholder="Dockerfile" clearable /><span class="hint field-hint">仅 build 模式；留空使用构建上下文里的 Dockerfile。</span></div>
          </div>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">4</span><div><h4>端口映射</h4><p>宿主机端口和容器端口一一对应；hostIP 留空表示监听所有地址。</p></div></div>
          <div class="editor">
            <div class="editor-head ports-grid"><span>宿主端口</span><span></span><span>容器端口</span><span>协议</span><span>绑定 IP</span><span></span></div>
            <div v-for="(port,index) in projectForm.ports" :key="index" class="editor-row ports-grid">
              <label class="editor-cell" data-label="宿主端口"><el-input-number v-model="port.host" class="row-number" :min="1" :max="65535" controls-position="right" placeholder="8080" aria-label="宿主端口" /></label>
              <span class="editor-arrow">→</span>
              <label class="editor-cell" data-label="容器端口"><el-input-number v-model="port.container" class="row-number" :min="1" :max="65535" controls-position="right" placeholder="80" aria-label="容器端口" /></label>
              <label class="editor-cell" data-label="协议"><el-select v-model="port.protocol" class="ui-select row-select" aria-label="协议"><el-option label="tcp" value="tcp"/><el-option label="udp" value="udp"/></el-select></label>
              <label class="editor-cell" data-label="绑定 IP"><el-input v-model="port.hostIp" class="row-input" placeholder="留空为全部地址" aria-label="绑定 IP" /></label>
              <div class="editor-cell editor-cell-action"><el-button link type="danger" @click="removePort(index)">删除</el-button></div>
            </div>
            <div v-if="!projectForm.ports.length" class="editor-empty">还没有端口；Web 服务通常添加 8080 → 80。</div>
            <div class="editor-actions"><el-button size="small" @click="addPort">＋ 添加端口</el-button></div>
          </div>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">5</span><div><h4>环境变量</h4><p>每个变量单独设置名称、值和是否敏感。勾选“敏感”后，API、预览、日志和审计会用掩码显示。</p></div></div>
          <div class="editor">
            <div class="editor-head env-grid"><span>变量名</span><span>值</span><span>敏感</span><span></span></div>
            <div v-for="entry in envEntries()" :key="entry.key" class="editor-row env-grid">
              <label class="editor-cell" data-label="变量名"><el-input class="row-input mono" :model-value="entry.key" @change="renameEnvKey(entry.key, $event)" placeholder="KEY" aria-label="变量名" /></label>
              <label class="editor-cell" data-label="值"><el-input class="row-input" :model-value="entry.value" @input="setEnvValue(entry.key, $event)" placeholder="VALUE" aria-label="变量值" /></label>
              <label class="check-line editor-check editor-cell" data-label="敏感" title="只影响展示和日志打码，不改变容器里的真实值"><el-checkbox :model-value="entry.secret" @change="setEnvSecret(entry.key, $event)" aria-label="敏感" /></label>
              <div class="editor-cell editor-cell-action"><el-button link type="danger" @click="removeEnvVar(entry.key)">删除</el-button></div>
            </div>
            <div v-if="!envEntries().length" class="editor-empty">还没有环境变量；需要时添加 KEY=VALUE。</div>
            <div class="editor-actions"><el-button size="small" @click="addEnvVar">＋ 添加环境变量</el-button></div>
          </div>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">6</span><div><h4>挂载</h4><p>挂载只引用路径，不会创建目录或文件。workspace=工作区相对路径；code=代码目录相对路径；host=允许的宿主绝对路径；volume=Docker 命名卷。</p></div></div>
          <div class="editor">
            <div class="editor-head volumes-grid"><span>来源类型</span><span>来源</span><span>容器内路径</span><span>只读</span><span></span></div>
            <div v-for="(volume,index) in projectForm.volumes" :key="index" class="editor-row volumes-grid">
              <label class="editor-cell" data-label="来源类型"><el-select v-model="volume.sourceType" class="ui-select row-select" aria-label="来源类型"><el-option label="工作区相对路径" value="workspace"/><el-option label="代码目录相对路径" value="code"/><el-option label="宿主绝对路径" value="host"/><el-option label="命名卷" value="volume"/></el-select></label>
              <label class="editor-cell" data-label="来源"><el-input class="row-input" v-model="volume.source" :placeholder="volume.sourceType==='host' ? '/srv/app-config/my-app 或该目录下的单个文件' : volume.sourceType==='volume' ? 'data-volume' : '. 或 runtime/logs'" aria-label="挂载来源" /></label>
              <label class="editor-cell" data-label="容器内路径"><el-input class="row-input" v-model="volume.target" placeholder="/application" aria-label="容器内路径" /></label>
              <label class="check-line editor-check editor-cell" data-label="只读" title="勾选后容器只能读取该挂载"><el-checkbox v-model="volume.readOnly" aria-label="只读" /></label>
              <div class="editor-cell editor-cell-action"><el-button link type="danger" @click="removeVolume(index)">删除</el-button></div>
            </div>
            <div v-if="!projectForm.volumes.length" class="editor-empty">还没有挂载；Yii 项目通常需要 code:. → /application。只使用镜像里的代码时可以完全不挂代码。</div>
            <div class="editor-actions"><el-button size="small" @click="addVolume">＋ 添加挂载</el-button></div>
          </div>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">7</span><div><h4>文件与目录</h4><p>创建文件、创建目录和修改权限与 Docker 挂载分开配置。每条资源可选择工作区、代码目录或宿主绝对路径作为基准。</p></div></div>
          <div class="form-subhead"><h5>准备目录</h5><p>不存在会创建，已存在会重新应用权限。递归时分别设置目录和文件权限；递归会跳过 .git 和符号链接。</p></div>
          <div class="editor">
            <div class="editor-head prepare-grid"><span>基准</span><span>路径</span><span>目录权限</span><span>递归</span><span>递归目录权限</span><span>递归文件权限</span><span></span></div>
            <div v-for="(dir,index) in projectForm.prepareDirs" :key="index" class="editor-row prepare-grid">
              <label class="editor-cell" data-label="基准"><el-select v-model="dir.base" class="ui-select row-select" aria-label="基准"><el-option label="工作区" value="workspace"/><el-option label="代码目录" value="code"/><el-option label="宿主绝对路径" value="host"/></el-select></label>
              <label class="editor-cell" data-label="路径"><el-input class="row-input" v-model="dir.path" :placeholder="dir.base==='host' ? '/srv/config' : 'runtime/logs'" aria-label="目录路径" /></label>
              <label class="editor-cell" data-label="目录权限"><el-select v-model="dir.mode" class="ui-select row-select" filterable allow-create default-first-option placeholder="0775" aria-label="目录权限"><el-option v-for="mode in resourceModes" :key="mode" :label="mode" :value="mode"/></el-select></label>
              <label class="check-line editor-check editor-cell" data-label="递归" title="递归修改目录内已有文件和子目录"><el-checkbox v-model="dir.recursive" aria-label="递归" /></label>
              <label class="editor-cell" data-label="递归目录权限"><el-select v-model="dir.dirMode" class="ui-select row-select" :disabled="!dir.recursive" filterable allow-create default-first-option placeholder="0775" aria-label="递归目录权限"><el-option v-for="mode in resourceModes" :key="mode" :label="mode" :value="mode"/></el-select></label>
              <label class="editor-cell" data-label="递归文件权限"><el-select v-model="dir.fileMode" class="ui-select row-select" :disabled="!dir.recursive" filterable allow-create default-first-option placeholder="0644" aria-label="递归文件权限"><el-option v-for="mode in resourceModes" :key="mode" :label="mode" :value="mode"/></el-select></label>
              <div class="editor-cell editor-cell-action"><el-button link type="danger" @click="removePrepareDir(index)">删除</el-button></div>
            </div>
            <div v-if="!projectForm.prepareDirs.length" class="editor-empty">没有准备目录；挂载源不存在且需要平台创建时，在这里显式添加。</div>
            <div class="editor-actions"><el-button size="small" @click="addPrepareDir">＋ 添加目录</el-button></div>
          </div>
          <div class="form-subhead"><h5>托管文件（外部粘贴完整内容）</h5><p>文件写入所选基准目录，和挂载独立。项目列表、详情、任务和日志不显示内容；管理员再次编辑时会加载已保存内容。</p></div>
          <div class="managed-file-actions">
            <el-button v-if="projectForm.workspacePath" size="small" @click="addManagedFileSuggestion('docker/config/config.json')">＋ config.json（代码目录）</el-button>
            <el-button v-if="projectForm.workspacePath" size="small" @click="addManagedFileSuggestion('docker/config/htpasswd')">＋ htpasswd（代码目录）</el-button>
            <el-button v-if="projectForm.workspacePath" size="small" @click="addManagedFile('workspace')">＋ 其他文件（工作区）</el-button>
            <el-button size="small" @click="addManagedFile('host')">＋ 其他文件（宿主路径）</el-button>
          </div>
          <div class="managed-files">
            <div v-for="(file,index) in projectForm.managedFiles" :key="index" class="managed-file-card">
              <div class="managed-file-head">
                <div class="field"><label>基准</label><el-select v-model="file.base" class="ui-select"><el-option label="工作区" value="workspace"/><el-option label="代码目录" value="code"/><el-option label="宿主绝对路径" value="host"/></el-select></div>
                <div class="field"><label>文件路径</label><el-input v-model="file.path" :placeholder="file.base==='host' ? '/srv/config/app.json' : 'docker/config/config.json'" /></div>
                <div class="field managed-mode-field"><label>权限</label><el-select v-model="file.mode" class="ui-select" filterable allow-create default-first-option placeholder="0644"><el-option v-for="mode in resourceModes" :key="mode" :label="mode" :value="mode"/></el-select></div>
                <div class="managed-file-meta">
                  <el-tag v-if="file.hasContent" type="info" effect="plain">已保存 · {{ formatBytes(file.size) }}</el-tag>
                  <el-tag v-else type="success" effect="plain">新文件</el-tag>
                  <el-button link type="danger" @click="removeManagedFile(index)">删除</el-button>
                </div>
              </div>
              <div class="field"><label>完整内容</label><el-input class="managed-file-content" v-model="file.content" type="textarea" :rows="8" :placeholder="file.hasContent ? '已保存，留空保持原内容；粘贴新内容会整体覆盖' : '粘贴完整文件内容，不能为空'" /><span class="hint field-hint">{{ file.hasContent ? '已加载保存内容；清空后保存表示保持旧内容，不会把文件改成空文件。' : '新文件必须填写完整内容；单个文件最多 256 KiB。' }}</span></div>
            </div>
            <div v-if="!projectForm.managedFiles.length" class="editor-empty">还没有托管文件；需要完整 config.json、htpasswd 时从这里添加。纯镜像项目把基准选为“宿主绝对路径”，再在挂载里引用同一路径。</div>
          </div>
        </div>

        <div class="form-section">
          <div class="form-section-head"><span class="form-step">8</span><div><h4>备注与预览</h4><p>检查最终参数；备注只给平台使用者看，不参与部署。</p></div></div>
          <div class="field"><label>备注</label><el-input v-model="projectForm.notes" type="textarea" :rows="3" placeholder="可选，例如负责人、用途或特殊说明" /><span class="hint field-hint">不参与部署，只用于记录和交接。</span></div>
          <div class="preview-head"><strong>docker create 预览</strong><span>敏感变量会打码；保存只写配置，不会启动容器。</span></div>
          <div class="preview">{{ previewCommand }}</div>
        </div>
      <template #footer><el-button @click="closeProjectModal">取消</el-button><el-button type="primary" :loading="projectModalSaving" @click="saveProject">{{ projectModalSaving ? '保存中...' : '保存项目' }}</el-button></template>
    </modal-shell>

    <modal-shell v-if="helpModal" overlay-class="help-overlay" modal-class="help-modal" @close="helpModal=false">
      <template #head><div><h3>项目配置说明</h3><div class="hint">按字段查用途和示例，不需要一次全部记住。</div></div></template>
        <div v-for="section in projectGuide" :key="section.title" class="guide-section">
          <h4>{{ section.title }}</h4>
          <p v-if="section.intro" class="guide-intro">{{ section.intro }}</p>
          <div v-for="item in section.items" :key="item.name" class="guide-item">
            <div class="guide-name">{{ item.name }}</div>
            <div class="guide-text">{{ item.text }}</div>
            <div v-if="item.example" class="guide-example mono">示例：{{ item.example }}</div>
          </div>
        </div>
      <template #footer><el-button type="primary" @click="helpModal=false">知道了</el-button></template>
    </modal-shell>

    <modal-shell v-if="discoverModal" modal-class="wide management-modal" @close="closeDiscover">
      <template #head>
        <div class="modal-title-group">
          <div class="management-title"><h3>扫描 Docker 容器</h3><p>选择主机上已有容器，确认纳管方式和目录。</p></div>
          <el-tag type="info" effect="plain">{{ discoverItems.length }} 个结果</el-tag>
        </div>
      </template>
      <div class="form-intro management-intro">
        <div><strong>从现有容器接管</strong><div class="hint">compose 容器建议使用“仅接管”；选择“可部署”后，平台会按当前镜像、端口和可识别挂载保存重建配置。</div></div>
      </div>
      <div class="form-section">
        <div class="form-section-head"><span class="form-step">1</span><div><h4>筛选容器</h4><p>按容器名或镜像搜索，也可以包含已停止容器。</p></div></div>
        <div class="management-toolbar">
          <el-input v-model="discoverQuery" class="management-search" placeholder="按容器名或镜像搜索" clearable @keyup.enter="loadDiscover"></el-input>
          <el-checkbox v-model="discoverAll">包含已停止容器</el-checkbox>
          <el-button type="primary" :loading="discoverLoading" @click="loadDiscover">{{ discoverLoading ? '扫描中...' : '重新扫描' }}</el-button>
        </div>
      </div>
      <div class="form-section">
        <div class="form-section-head"><span class="form-step">2</span><div><h4>扫描结果</h4><p>确认容器、镜像和端口后，点击“纳管配置”继续。</p></div><el-tag type="info" effect="plain">{{ discoverItems.length }} 个</el-tag></div>
        <el-table v-if="discoverItems.length" :data="discoverItems" row-key="name" class="ops-table management-table" :empty-text="discoverLoading ? '正在扫描容器...' : '没有发现符合条件的容器'">
          <el-table-column label="容器" min-width="230"><template #default="{ row }"><strong class="management-name">{{ row.name }}</strong><div class="management-meta"><el-tag v-if="row.composeProject" type="info" effect="plain">compose · {{ row.composeProject }}</el-tag><el-tag v-if="row.projectId" type="success" effect="plain">已纳管 #{{ row.projectId }}</el-tag></div><div v-if="row.warnings && row.warnings.length" class="management-warnings"><div v-for="warning in row.warnings" :key="warning">{{ warning }}</div></div></template></el-table-column>
          <el-table-column label="镜像" min-width="230"><template #default="{ row }"><span class="mono small-text">{{ row.image }}</span></template></el-table-column>
          <el-table-column label="状态" min-width="95"><template #default="{ row }"><el-tag :type="row.state==='running' ? 'success' : 'info'" effect="light" round>{{ containerStateText(row.state || row.status) }}</el-tag></template></el-table-column>
          <el-table-column label="端口" min-width="180"><template #default="{ row }"><span class="small-text">{{ (row.ports || []).map(p => p.hostPort + '→' + p.containerPort).join(', ') || '-' }}</span></template></el-table-column>
          <el-table-column label="工作区候选" min-width="220"><template #default="{ row }"><span class="small-text mono management-path" :title="(row.workspacePathCandidates || []).join(' | ')">{{ row.workspacePath || (row.workspacePathCandidates && row.workspacePathCandidates.length ? row.workspacePathCandidates[0] : '-') }}</span></template></el-table-column>
          <el-table-column label="操作" width="110" fixed="right"><template #default="{ row }"><el-button v-if="!row.projectId" type="primary" size="small" class="management-action" @click="openAdopt(row)">纳管配置</el-button></template></el-table-column>
        </el-table>
        <div v-else class="management-empty">{{ discoverLoading ? '正在扫描容器...' : '没有发现符合条件的容器' }}</div>
      </div>
      <template #footer><el-button @click="closeDiscover">关闭</el-button></template>
    </modal-shell>

    <modal-shell v-if="adoptModal" modal-class="wide project-modal management-modal" @close="closeAdopt">
      <template #head>
        <div class="modal-title-group">
          <div class="management-title"><h3>纳管容器</h3><p class="mono">{{ adoptForm.containerName }}</p></div>
          <el-tag :type="adoptForm.mode === 'observed' ? 'info' : 'primary'" effect="plain">{{ adoptForm.mode === 'observed' ? '仅接管' : '可部署' }}</el-tag>
        </div>
      </template>
      <el-alert v-if="adoptError" :title="adoptError" type="error" :closable="false" show-icon class="form-alert" />
      <div class="form-intro">
        <div><strong>确认接管配置</strong><div class="hint">纳管只保存平台配置，不会启动或重建当前容器。需要创建或重建时，回到项目详情执行部署。</div></div>
      </div>
      <div class="form-section">
        <div class="form-section-head"><span class="form-step">1</span><div><h4>容器概况</h4><p>以下信息来自当前 Docker 容器，纳管后用于识别和展示。</p></div></div>
        <div v-if="adoptItem" class="adopt-overview">
          <div class="adopt-overview-item span-2"><span>镜像</span><strong class="mono">{{ adoptItem.image }}</strong></div>
          <div class="adopt-overview-item"><span>端口</span><strong>{{ (adoptItem.ports || []).map(p => p.hostPort + '→' + p.containerPort).join(', ') || '-' }}</strong></div>
          <div class="adopt-overview-item"><span>目录候选</span><strong class="mono">{{ (adoptItem.workspacePathCandidates || []).join(', ') || '-' }}</strong></div>
        </div>
        <div v-if="adoptItem && adoptItem.warnings && adoptItem.warnings.length" class="adopt-warning-list">
          <div v-for="warning in adoptItem.warnings" :key="warning">{{ warning }}</div>
        </div>
      </div>
      <div class="form-section">
        <div class="form-section-head"><span class="form-step">2</span><div><h4>基础信息</h4><p>设置平台显示名称、筛选环境和接管方式。</p></div></div>
        <div class="form-grid">
          <div class="field"><label>项目名称 <span class="req">*</span></label><el-input v-model="adoptForm.name" clearable /><span class="hint">平台内显示名，建议与容器名一致或使用“业务-环境”。</span></div>
          <div class="field"><label>环境</label><el-input v-model="adoptForm.env" placeholder="dev / test / prod" clearable /><span class="hint">用于列表筛选，如 dev、test、prod。</span></div>
          <div class="field span-2"><label>纳管模式</label><el-select v-model="adoptForm.mode" class="ui-select"><el-option label="仅接管（只管理已有容器，推荐 compose）" value="observed"/><el-option label="可部署（允许按平台配置重建容器）" value="managed"/></el-select><span class="hint">仅接管不会重建容器；可部署会保存当前镜像、端口和可识别挂载，供后续部署使用。</span></div>
        </div>
      </div>
      <div class="form-section">
        <div class="form-section-head"><span class="form-step">3</span><div><h4>工作区与运行环境</h4><p>目录用于识别 bind mount；仅接管和纯镜像项目可以留空工作区。</p></div></div>
        <div class="form-grid">
          <div class="field span-2"><label>工作区目录（宿主机绝对路径）</label><el-select v-model="adoptForm.workspacePath" class="ui-select" filterable allow-create clearable default-first-option placeholder="/srv/apps/my-project"><el-option v-for="candidate in (adoptItem && adoptItem.workspacePathCandidates) || []" :key="candidate" :label="candidate" :value="candidate"/></el-select><span class="hint">可直接输入绝对路径，或从目录候选中选择；路径必须位于 OPS_PROJECTS_ROOTS 下。bind mount 会按工作区、代码目录或允许的宿主路径分类。</span></div>
          <div class="field"><label>代码子目录</label><el-input v-model="adoptForm.codePath" placeholder="." clearable /><span class="hint">相对工作区，默认 .。</span></div>
          <div class="field"><label>容器工作目录</label><el-input v-model="adoptForm.workingDir" placeholder="/application" clearable /><span class="hint">容器内绝对路径，可留空。</span></div>
          <div class="field"><label>runtime key</label><el-select v-model="adoptForm.runtime" class="ui-select"><el-option label="Yii2" value="yii2"/><el-option label="PHP" value="php"/><el-option label="Python" value="python"/><el-option label="自定义" value="custom"/></el-select><span class="hint">项目类型标记，不自动添加文件或挂载。</span></div>
        </div>
        <div class="form-subhead adopt-git-head"><div><h5>Git 同步</h5><p>需要平台部署前拉取代码时启用；仅接管容器保持关闭即可。</p></div><el-checkbox v-model="adoptForm.gitEnabled">启用 Git 同步</el-checkbox></div>
        <div v-if="adoptForm.gitEnabled" class="form-grid">
          <div class="field span-2"><label>Git URL</label><el-input v-model="adoptForm.gitUrl" placeholder="git@gitlab.example.com:group/repo.git" clearable /></div>
          <div class="field"><label>Remote</label><el-input v-model="adoptForm.gitRemote" clearable /></div>
          <div class="field"><label>Branch</label><el-input v-model="adoptForm.gitBranch" clearable /></div>
        </div>
      </div>
      <div class="form-section">
        <div class="form-section-head"><span class="form-step">4</span><div><h4>纳管说明</h4><p>确认保存后的管理边界。</p></div></div>
        <div class="management-notes">
          <div>仅接管模式不会重建容器，只管理运行状态、日志和终端。</div>
          <div>可部署模式首次部署时会校验同名容器和挂载；后续按平台保存的规格重建。</div>
          <div>现有容器的环境变量会全部导入并默认标记为敏感；需要显示或取消打码时，到项目编辑里调整“敏感”勾选。</div>
        </div>
      </div>
      <template #footer><el-button @click="closeAdopt">取消</el-button><el-button type="primary" :loading="adoptSaving" @click="submitAdopt">{{ adoptSaving ? '纳管中...' : '确认纳管' }}</el-button></template>
    </modal-shell>

    <modal-shell v-if="jobView" modal-class="wide" :title="'任务 #' + jobView.id + ' · ' + jobStatusText(jobView.status)" @close="closeJobView"><div class="kv"><div class="k">项目</div><div class="v">{{ jobView.projectName || '-' }}</div><div class="k">类型</div><div class="v">{{ jobTypeText(jobView.type) }}</div><div class="k">操作人</div><div class="v">{{ jobView.operatorUsername }} · {{ jobView.operatorIp }}</div><div class="k">摘要</div><div class="v">{{ jobView.summary }}</div><div class="k">耗时</div><div class="v">{{ jobView.durationMs }} ms</div></div><div class="section-title">日志</div><pre class="log-view">{{ jobLog || '暂无日志' }}</pre></modal-shell>

    <modal-shell v-if="userModal" title="新建用户" @close="closeUserModal"><div class="field"><label>用户名</label><el-input v-model.trim="userForm.username" placeholder="ops-user" clearable /></div><div class="field"><label>临时密码</label><el-input v-model="userForm.password" type="password" placeholder="至少 12 位" /></div><p class="hint">首次登录会强制修改密码。</p><template #footer><el-button @click="closeUserModal">取消</el-button><el-button type="primary" @click="createUser">创建</el-button></template></modal-shell>

    <modal-shell v-if="dialog" overlay-class="dialog-overlay" :modal-class="['dialog-modal', {'dialog-danger': dialog.tone === 'danger'}]" @close="cancelDialog">
      <template #head>
        <div class="dialog-heading">
          <span class="dialog-mark">{{ dialog.tone === 'danger' ? '!' : '?' }}</span>
          <div><h3>{{ dialog.title }}</h3><div v-if="dialog.message" class="hint dialog-subtitle">{{ dialog.message }}</div></div>
        </div>
      </template>
        <div v-if="dialog.details.length" class="dialog-details">
          <div v-for="(line, index) in dialog.details" :key="index" class="dialog-detail">{{ line }}</div>
        </div>
        <el-radio-group v-if="dialog.choices.length" v-model="dialog.choiceValue" class="dialog-choices">
          <el-radio v-for="item in dialog.choices" :key="item.key" :value="item.key" border class="dialog-choice">
            <span><strong>{{ item.label }}</strong><small v-if="item.description">{{ item.description }}</small></span>
          </el-radio>
        </el-radio-group>
        <div v-if="dialog.checkboxes.length" class="dialog-checks">
          <el-checkbox v-for="item in dialog.checkboxes" :key="item.key" v-model="item.value" class="dialog-check">
            <span><strong>{{ item.label }}</strong><small v-if="item.description">{{ item.description }}</small></span>
          </el-checkbox>
        </div>
        <div v-if="dialog.input" class="field dialog-input">
          <label>{{ dialog.inputLabel }}</label>
          <el-input v-model="dialog.inputValue" :type="dialog.inputType" :placeholder="dialog.inputPlaceholder" :autocomplete="dialog.inputType === 'password' ? 'new-password' : 'off'" @input="dialog.inputError = ''" @keyup.enter="acceptDialog" />
          <span v-if="dialog.inputHint" class="hint">{{ dialog.inputHint }}</span>
          <span v-if="dialog.inputError" class="dialog-input-error">{{ dialog.inputError }}</span>
        </div>
      <template #footer>
        <el-button @click="cancelDialog">{{ dialog.cancelText }}</el-button>
        <el-button :type="dialog.tone === 'danger' ? 'danger' : 'primary'" @click="acceptDialog">{{ dialog.confirmText }}</el-button>
      </template>
    </modal-shell>
  </div>
  `
});
app.component("ModalShell", ModalShell);
app.use(ElementPlus, { locale: ElementPlusLocaleZhCn });
app.mount("#app");
