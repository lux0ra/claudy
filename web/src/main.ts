import { mount } from 'svelte';
import './app.css';
import { initI18n } from './lib/i18n/index.svelte';
import App from './App.svelte';

initI18n().then(() => {
  mount(App, {
    target: document.getElementById('app')!,
  });
});
