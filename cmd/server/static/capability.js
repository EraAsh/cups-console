// 纯函数集合：份数上限计算，浏览器和 node 测试共用同一份实现。
(function (root) {
  const PRODUCT_MAX_COPIES = 99;

  function effectiveCopyLimit(c) {
    if (!c) return 1;
    const hasEffective = typeof c.effective_max_copies === 'number' && c.effective_max_copies > 0;
    if (hasEffective) return c.effective_max_copies;
    const legacy = typeof c.max_copies === 'number' && c.max_copies > 0 ? c.max_copies : 1;
    return Math.min(legacy, PRODUCT_MAX_COPIES);
  }

  if (typeof module !== 'undefined' && module.exports) {
    module.exports = { PRODUCT_MAX_COPIES, effectiveCopyLimit };
  }
  root.effectiveCopyLimit = effectiveCopyLimit;
  root.PRODUCT_MAX_COPIES = PRODUCT_MAX_COPIES;
})(typeof window !== 'undefined' ? window : globalThis);
