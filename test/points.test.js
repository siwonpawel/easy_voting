import test from 'node:test';
import assert from 'node:assert/strict';

import { EUROVISION_POINTS, pointsForPosition, pointsScale } from '../js/logic/points.js';

test('the classic Eurovision scale is 12, 10, 8, 7, 6, 5, 4, 3, 2, 1', () => {
  assert.deepEqual([...EUROVISION_POINTS], [12, 10, 8, 7, 6, 5, 4, 3, 2, 1]);
});

test('10 songs get the full scale and no zeros', () => {
  assert.deepEqual(pointsScale(10), [12, 10, 8, 7, 6, 5, 4, 3, 2, 1]);
});

test('fewer than 10 songs get a truncated scale with no zeros', () => {
  assert.deepEqual(pointsScale(5), [12, 10, 8, 7, 6]);
  assert.deepEqual(pointsScale(3), [12, 10, 8]);
  assert.deepEqual(pointsScale(1), [12]);
});

test('more than 10 songs get zeros from position 11 onwards', () => {
  assert.deepEqual(pointsScale(12), [12, 10, 8, 7, 6, 5, 4, 3, 2, 1, 0, 0]);
  assert.deepEqual(pointsScale(15).slice(9), [1, 0, 0, 0, 0, 0]);
});

test('pointsForPosition maps every position for a 12-song voting', () => {
  const expected = [12, 10, 8, 7, 6, 5, 4, 3, 2, 1, 0, 0];
  expected.forEach((points, index) => {
    assert.equal(pointsForPosition(index + 1, 12), points, `position ${index + 1}`);
  });
});

test('pointsForPosition uses the descending scale for small votings', () => {
  assert.deepEqual(
    [1, 2, 3, 4, 5].map((position) => pointsForPosition(position, 5)),
    [12, 10, 8, 7, 6],
  );
  assert.equal(pointsForPosition(3, 3), 8);
});

test('pointsForPosition returns 0 outside the ranking', () => {
  assert.equal(pointsForPosition(0, 12), 0);
  assert.equal(pointsForPosition(-2, 12), 0);
  assert.equal(pointsForPosition(13, 12), 0);
  assert.equal(pointsForPosition(4, 3), 0);
  assert.equal(pointsForPosition(1, 0), 0);
});

test('pointsScale tolerates odd input', () => {
  assert.deepEqual(pointsScale(0), []);
  assert.deepEqual(pointsScale(-4), []);
  assert.deepEqual(pointsScale(undefined), []);
  assert.deepEqual(pointsScale('3'), [12, 10, 8]);
});
