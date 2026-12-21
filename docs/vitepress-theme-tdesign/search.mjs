// VitePress 同时在构建器和浏览器调用分词函数，保持函数自包含。
export const localSearch = {
  provider: 'local',
  options: {
    miniSearch: {
      options: {
        tokenize: (value) => {
          const words = value.match(/[\p{Script=Han}]+|[a-z0-9_]+/giu) || []
          return words.flatMap(word => {
            if (!/^\p{Script=Han}/u.test(word) || word.length < 3) return [word]
            return Array.from({ length: word.length - 1 }, (_, i) => word.slice(i, i + 2))
          })
        }
      },
      searchOptions: { fuzzy: false, prefix: true }
    },
    translations: {
      button: { buttonText: '搜索文档', buttonAriaLabel: '搜索文档' },
      modal: {
        displayDetails: '显示详细信息', resetButtonTitle: '清除搜索', backButtonTitle: '返回',
        noResultsText: '未找到相关文档', footer: { selectText: '打开', navigateText: '选择', closeText: '关闭' }
      }
    }
  }
}
