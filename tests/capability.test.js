const test = require('node:test');
const assert = require('node:assert');
const { PRODUCT_MAX_COPIES, effectiveCopyLimit } = require('../cmd/server/static/capability.js');

test('使用后端返回的 effective_max_copies', () => {
  assert.equal(effectiveCopyLimit({ device_max_copies: 9999, effective_max_copies: 99 }), 99);
  assert.equal(effectiveCopyLimit({ device_max_copies: 10, effective_max_copies: 10 }), 10);
});

test('设备上限低于产品上限时取设备值', () => {
  assert.equal(effectiveCopyLimit({ device_max_copies: 5, effective_max_copies: 5 }), 5);
});

test('旧响应没有 effective_max_copies 时按产品上限截断', () => {
  assert.equal(effectiveCopyLimit({ max_copies: 9999 }), PRODUCT_MAX_COPIES);
  assert.equal(effectiveCopyLimit({ max_copies: 20 }), 20);
});

test('缺少能力时保守只给 1 份', () => {
  assert.equal(effectiveCopyLimit(null), 1);
  assert.equal(effectiveCopyLimit({}), 1);
  assert.equal(effectiveCopyLimit({ max_copies: 0 }), 1);
});
