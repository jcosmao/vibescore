import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import SearchView from './views/SearchView.vue'
import SongView from './views/SongView.vue'
import PublicSongView from './views/PublicSongView.vue'
import MidiTest from './views/MidiTest.vue'
import CreateView from './views/CreateView.vue'
import ConfigView from './views/ConfigView.vue'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'search', component: SearchView },
    { path: '/song/:id', name: 'song', component: SongView, props: true },
    { path: '/share/:token', name: 'share', component: PublicSongView, props: true },
    { path: '/midi', name: 'midi', component: MidiTest },
    { path: '/create', name: 'create', component: CreateView },
    { path: '/config', name: 'config', component: ConfigView },
  ],
})

createApp(App).use(router).mount('#app')
