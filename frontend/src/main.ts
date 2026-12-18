import { createApp } from "vue";
import { createPinia } from "pinia";
import App from "./App.vue";
import "./style.css";

// Guacamole decodes display images with ImageDecoder when the web view has it,
// and a failed decode there blocks every later frame. Without it the library
// loads images the older way, which carries on past a bad one. Apple's WebKit
// only: that is where the freezes were reported.
if (navigator.vendor === "Apple Computer, Inc.") {
  Object.defineProperty(window, "ImageDecoder", { value: undefined, configurable: true });
}

const app = createApp(App);
// Saving and deleting would otherwise fail without a word.
app.config.errorHandler = (err) => {
  console.error(err);
  window.alert(err instanceof Error ? err.message : String(err));
};
app.use(createPinia());
app.mount("#app");

if ("serviceWorker" in navigator) {
  window.addEventListener("load", () => {
    navigator.serviceWorker.register("/sw.js").catch(() => {});
  });
}
