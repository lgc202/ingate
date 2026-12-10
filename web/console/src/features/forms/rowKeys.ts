import { useState } from 'react';

// Form values keep their API shape. Immutable updates carry the row's existing identity forward.
export function useRowKeys() {
  const [keys] = useState(() => new WeakMap<object, number>());
  const [sequence] = useState(() => ({ next: 0 }));

  function keyFor(row: object): number {
    const existing = keys.get(row);
    if (existing !== undefined) return existing;
    const key = sequence.next++;
    keys.set(row, key);
    return key;
  }

  function replace<T extends object>(row: T, next: T): T {
    keys.set(next, keyFor(row));
    return next;
  }

  return { keyFor, replace };
}
