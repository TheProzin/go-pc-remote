'use strict';

const SHELL_CACHE = 'gpcr-shell-v7';
const API_CACHE = 'gpcr-api-v7';
const SHELL = [
  '/',
  '/static/style.css?v=7',
  '/static/app.js?v=7',
  '/static/icon-192.png?v=7',
  '/static/icon-512.png?v=7',
  '/static/apple-touch-icon.png?v=7',
  '/manifest.webmanifest',
];

self.addEventListener('install', (event) => {
  event.waitUntil((async () => {
    const cache = await caches.open(SHELL_CACHE);
    // addAll falharia inteiro se / ainda não tivesse cookie; cada item é
    // independente para o shell continuar instalável.
    await Promise.allSettled(SHELL.map((url) => cache.add(url)));
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    const names = await caches.keys();
    await Promise.all(
      names
        .filter((name) => name !== SHELL_CACHE && name !== API_CACHE)
        .map((name) => caches.delete(name))
    );
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', (event) => {
  const request = event.request;
  if (request.method !== 'GET') return;

  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;

  if (url.pathname.startsWith('/api/')) {
    // SSE não pode ser cacheado (fica aberto); as demais chamadas são
    // network-first com o último estado como reserva.
    if (url.pathname === '/api/events') return;
    event.respondWith(networkFirst(request));
    return;
  }

  if (request.mode === 'navigate') {
    // Só a raiz alimenta o shell offline. /qr usa token e não deve substituir
    // a PWA em cache nem guardar a credencial.
    if (url.pathname === '/' || url.pathname === '/index.html') {
      event.respondWith(networkFirstShell(request));
    } else {
      event.respondWith(fetch(request));
    }
    return;
  }

  event.respondWith(cacheFirst(request));
});

async function networkFirst(request) {
  try {
    const response = await fetch(request);
    // Respeita Cache-Control: no-store (inclusive /api/qr, que carrega token).
    const cacheControl = (response.headers.get('Cache-Control') || '').toLowerCase();
    if (response.ok && !cacheControl.includes('no-store')) {
      const cache = await caches.open(API_CACHE);
      cache.put(request, response.clone());
    }
    return response;
  } catch (err) {
    const cached = await caches.match(request);
    if (cached) return cached;
    throw err;
  }
}

async function networkFirstShell(request) {
  try {
    const response = await fetch(request);
    if (response.ok) {
      const cache = await caches.open(SHELL_CACHE);
      cache.put('/', response.clone());
    }
    return response;
  } catch (err) {
    const cached = await caches.match('/');
    if (cached) return cached;
    throw err;
  }
}

async function cacheFirst(request) {
  const cached = await caches.match(request);
  if (cached) return cached;
  const response = await fetch(request);
  if (response.ok) {
    const cache = await caches.open(SHELL_CACHE);
    cache.put(request, response.clone());
  }
  return response;
}
