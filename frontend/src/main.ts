import { createPinia } from "pinia";
import { createApp } from "vue";

import "@xterm/xterm/css/xterm.css";
import "./style.css";
import App from "./App.vue";

// 桌面客户端里浏览器原生右键菜单的「重新加载」会重载整个 WebView，
// 后端随后 Close 掉全部 SSH 连接——用户看到的"终端被断开"就是这么来的。
// 终端自己的右键复制/粘贴由 xterm 的 contextmenu 监听处理，不依赖原生菜单；
// preventDefault 不会阻止事件传播，两者可以共存。
document.addEventListener("contextmenu", (event) => event.preventDefault(), true);

createApp(App).use(createPinia()).mount("#app");
