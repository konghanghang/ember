/**
 * 暖灰色板（50–900）。与 Tailwind 默认 gray 逐级对应，色相偏暖。
 * 修改时同步 src/assets/base.css 的文本 / 边框变量与设计规范 2.1。
 */
const warmGray = {
  50: '#FAF7F5',
  100: '#F3EEEB',
  200: '#E8E0DB',
  300: '#D6CBC5',
  400: '#A69A94',
  500: '#7B6F69',
  600: '#5F544F',
  700: '#4A403C',
  800: '#2F2826',
  900: '#1F1A1A',
  950: '#141010',
}

/** @type {import('tailwindcss').Config} */
export default {
  content: [
    "./index.html",
    "./src/**/*.{vue,js,ts,jsx,tsx}",
  ],
  theme: {
    extend: {
      colors: {
        // 暖灰色板：覆盖 Tailwind 默认 gray / slate，全站中性色统一偏暖，与首页放映厅一致。
        // 各级明度与默认 gray 基本对齐，保证 text-gray-500 等在白底上的对比度不下降。
        gray: warmGray,
        slate: warmGray,
        cinema: {
          bg: '#F7F3F0',      // 页面底色：暖白
          surface: '#FFFFFF', // 内容容器：纯白
          surfaceLight: '#F3EEEB', // 浅暖灰
        },
        ember: {
          DEFAULT: '#B3141D', // 丝绒红：与首页座椅一致
          glow: '#C8202A',
          dim: 'rgba(179, 20, 29, 0.1)',
          gold: '#F59E0B',
          teal: '#14B8A6',
        },
        text: {
          primary: '#1F1A1A',
          secondary: '#7B6F69',
          muted: '#A69A94',
        }
      },
      fontFamily: {
        sans: ['system-ui', 'sans-serif'],
        mono: ['monospace'],
      },
      boxShadow: {
        'soft': '0 4px 6px -1px rgba(0, 0, 0, 0.05), 0 2px 4px -1px rgba(0, 0, 0, 0.03)',
      }
    },
  },
  plugins: [],
  darkMode: 'class',
}
