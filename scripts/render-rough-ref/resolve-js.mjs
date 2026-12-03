// roughjs 的 bin 目录是 ESM，但内部 import 不带 .js 扩展名，node 直接加载会失败；这里补上扩展名。
export async function resolve(specifier, context, nextResolve) {
  try {
    return await nextResolve(specifier, context)
  } catch (e) {
    if (e && e.code === 'ERR_MODULE_NOT_FOUND' && (specifier.startsWith('.') || specifier.startsWith('/')) && !specifier.endsWith('.js')) {
      return nextResolve(specifier + '.js', context)
    }
    throw e
  }
}
