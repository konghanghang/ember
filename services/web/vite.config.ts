import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'path'
import { execFileSync } from 'child_process'

function readGitCommitSha() {
  try {
    return execFileSync('git', ['-C', path.resolve(import.meta.dirname, '../..'), 'rev-parse', '--short=12', 'HEAD'], {
      encoding: 'utf8',
    }).trim()
  } catch {
    return ''
  }
}

function readGitLatestTag() {
  const repoRoot = path.resolve(import.meta.dirname, '../..')
  try {
    return execFileSync('git', ['-C', repoRoot, 'describe', '--tags', '--abbrev=0'], {
      encoding: 'utf8',
    }).trim()
  } catch {
    try {
      const tags = execFileSync('git', ['-C', repoRoot, 'tag', '--sort=-v:refname'], {
        encoding: 'utf8',
      }).trim()
      return tags.split('\n')[0]?.trim() || ''
    } catch {
      return ''
    }
  }
}

const gitCommitSha = process.env.VITE_GIT_COMMIT_SHA?.trim() || process.env.GITHUB_SHA?.slice(0, 12) || readGitCommitSha()
const gitTag =
  process.env.VITE_GIT_TAG?.trim() ||
  (process.env.GITHUB_REF_TYPE === 'tag' ? process.env.GITHUB_REF_NAME?.trim() : '') ||
  readGitLatestTag()
const githubRepository = process.env.VITE_GITHUB_REPOSITORY?.trim() || process.env.GITHUB_REPOSITORY?.trim() || 'konghanghang/ember'
const githubRepositoryUrl = process.env.VITE_GITHUB_REPOSITORY_URL?.trim() || `https://github.com/${githubRepository}`

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [vue()],
  define: {
    'import.meta.env.VITE_GIT_COMMIT_SHA': JSON.stringify(gitCommitSha),
    'import.meta.env.VITE_GIT_TAG': JSON.stringify(gitTag),
    'import.meta.env.VITE_GITHUB_REPOSITORY': JSON.stringify(githubRepository),
    'import.meta.env.VITE_GITHUB_REPOSITORY_URL': JSON.stringify(githubRepositoryUrl),
  },
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, './src'),
    },
  },
  build: {
    // 沿用 Vite 5 的默认兼容范围，覆盖 iOS 14 起的 Safari 与 Telegram 内置浏览器
    target: ['es2020', 'edge88', 'firefox78', 'chrome87', 'safari14'],
    rolldownOptions: {
      output: {
        // 只拆共享度高、更新少的依赖以复用缓存；其余交给默认按路由切分
        codeSplitting: {
          groups: [
            {
              name: 'vue-vendor',
              test: /node_modules[\\/](vue|vue-router|pinia|@vue[\\/][^\\/]+|@vueuse[\\/](core|shared))[\\/]/,
              priority: 20,
            },
            { name: 'network-vendor', test: /node_modules[\\/]axios[\\/]/, priority: 10 },
          ],
        },
      },
    },
  },
  server: {
    port: 3000,
    proxy: {
      '/api': {
        target: 'http://localhost:8080', // Go API Backend
        changeOrigin: true,
      }
    }
  }
})
