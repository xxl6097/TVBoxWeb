<script setup lang="ts">
const emit = defineEmits<{ (e: 'agree'): void; (e: 'disagree'): void }>()

const policy = `欢迎使用夜帧影视。

本应用不含任何影视内容，仅提供界面、协议实现与播放器。看什么完全取决于你导入的 TVBox 配置（JSON）。

隐私说明：
1. 本应用不包含广告、统计 SDK 或第三方追踪。
2. 你的配置、播放历史、收藏等数据保存在你自行部署的服务端 data 目录中，由部署者控制；应用不会把它们上传到开发者服务器。
3. 是否启用账号登录由部署者决定；启用后账号仅用于本机鉴权。
4. 播放与海报请求会直接访问你填写的第三方站源、直播源或网盘地址。

隐私政策全文见：
https://s3a.abber.cn:88/public/privacy.html`
</script>

<template>
  <div class="consent">
    <div class="consent-card">
      <div class="consent-logo">
        <img src="/icons/app_icon.png" alt="夜帧影视" />
      </div>
      <h1 class="consent-title">夜帧影视</h1>
      <div class="consent-body">
        <pre class="consent-text">{{ policy }}</pre>
      </div>
      <div class="consent-actions">
        <el-button size="large" @click="emit('disagree')">不同意并退出</el-button>
        <el-button size="large" type="primary" @click="emit('agree')">同意并继续</el-button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.consent {
  position: fixed;
  inset: 0;
  background: var(--bg);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 5000;
}
.consent-card {
  width: 560px;
  max-width: 92vw;
  background: var(--surface);
  border-radius: 20px;
  padding: 32px;
  display: flex;
  flex-direction: column;
  align-items: center;
}
.consent-logo img {
  width: 72px;
  height: 72px;
  border-radius: 18px;
}
.consent-title {
  margin: 14px 0 18px;
  font-size: 22px;
}
.consent-body {
  width: 100%;
  max-height: 46vh;
  overflow-y: auto;
  background: var(--surface-2);
  border-radius: 12px;
  padding: 16px;
  margin-bottom: 20px;
}
.consent-text {
  margin: 0;
  white-space: pre-wrap;
  font-family: inherit;
  font-size: 13px;
  line-height: 1.7;
  color: var(--sub);
}
.consent-actions {
  display: flex;
  gap: 12px;
}
</style>
