import type { Action } from 'svelte/action';

type ContentMotion = { key: string | null; duration?: '--dur-content' | '--dur-content-tab' };

export const contentMotion: Action<HTMLElement, ContentMotion> = (node, { key }) => {
  let animation: Animation | undefined;
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
  const cancel = () => animation?.cancel();
  reduced.addEventListener('change', cancel);

  return {
    update({ key: next, duration = '--dur-content' }) {
      if (next === key) return;
      key = next;
      cancel();
      if (next === null || reduced.matches || !node.animate) return;

      const style = getComputedStyle(node);
      const time = style.getPropertyValue(duration).trim();
      const milliseconds = parseFloat(time) * (time.endsWith('ms') ? 1 : 1000);
      animation = node.animate(
        [{ opacity: 0, transform: 'translateY(5px)' }, { opacity: 1, transform: 'none' }],
        { duration: milliseconds, easing: style.getPropertyValue('--ease-spring').trim() || 'cubic-bezier(0.22, 1, 0.36, 1)' },
      );
    },
    destroy() {
      cancel();
      reduced.removeEventListener('change', cancel);
    },
  };
};
