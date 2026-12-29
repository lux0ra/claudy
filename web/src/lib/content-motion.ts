import type { Action } from 'svelte/action';
import type { TransitionConfig } from 'svelte/transition';

type ContentMotion = { key: string | null; duration?: '--dur-content' | '--dur-content-tab' };

// Quartic ease-out matching Apple/Emil strong deceleration curve (cubic-bezier(0.23, 1, 0.32, 1))
export function iosEase(t: number): number {
  const inv = 1 - t;
  return 1 - inv * inv * inv * inv;
}

// Smooth height/padding/margin collapse that also compensates Tailwind space-y-* and flex/grid row-gap
// so removing the element on the final frame produces 0px layout jump.
export function smoothSlide(
  node: Element,
  { duration = 230, easing = iosEase }: { duration?: number; easing?: (t: number) => number } = {},
): TransitionConfig {
  if (typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    return { duration: 0 };
  }

  const cs = getComputedStyle(node);
  const opacity = +cs.opacity;
  const height = parseFloat(cs.height) || 0;
  const paddingTop = parseFloat(cs.paddingTop) || 0;
  const paddingBottom = parseFloat(cs.paddingBottom) || 0;
  const marginTop = parseFloat(cs.marginTop) || 0;
  const marginBottom = parseFloat(cs.marginBottom) || 0;
  const borderTopWidth = parseFloat(cs.borderTopWidth) || 0;
  const borderBottomWidth = parseFloat(cs.borderBottomWidth) || 0;

  let gapComp = 0;
  const parent = node.parentElement;
  if (parent) {
    const pcs = getComputedStyle(parent);
    const isStackFlex = (pcs.display === 'flex' || pcs.display === 'inline-flex') && pcs.flexDirection.startsWith('column');
    const isGrid = pcs.display === 'grid' || pcs.display === 'inline-grid';
    const rowGap = parseFloat(pcs.rowGap) || 0;
    if ((isStackFlex || isGrid) && rowGap > 0 && parent.children.length > 1) {
      gapComp = rowGap;
    } else if (!node.nextElementSibling && node.previousElementSibling) {
      // Tailwind v4 space-y-* sets margin-bottom on :not(:last-child); compensate its sudden removal on exit.
      const cls = typeof parent.className === 'string' ? parent.className : '';
      if (/(?:^|\s)(?:[a-z0-9-]+:)*space-y-/.test(cls)) {
        gapComp = parseFloat(getComputedStyle(node.previousElementSibling).marginBottom) || 0;
      }
    }
  }

  return {
    duration,
    easing,
    css: (t) =>
      `overflow: hidden;` +
      `min-height: 0;` +
      `box-sizing: border-box;` +
      `opacity: ${Math.min(t * 1.45, 1) * opacity};` +
      `height: ${t * height}px;` +
      `padding-top: ${t * paddingTop}px;` +
      `padding-bottom: ${t * paddingBottom}px;` +
      `margin-top: ${t * marginTop - (1 - t) * gapComp}px;` +
      `margin-bottom: ${t * marginBottom}px;` +
      `border-top-width: ${t * borderTopWidth}px;` +
      `border-bottom-width: ${t * borderBottomWidth}px;`,
  };
}

// Interruptible two-phase tab/page transition: smoothly exits current view, swaps, then enters new view.
export function createTabTransition(opts: { exitMs?: number; enterMs?: number } = {}) {
  const exitMs = opts.exitMs ?? 135;
  const enterMs = opts.enterMs ?? 290;
  let anim: Animation | undefined;
  let seq = 0;

  function cancel() {
    seq++;
    anim?.cancel();
    anim = undefined;
  }

  function run(node: HTMLElement | null, swap: () => void) {
    const id = ++seq;
    const reduced = typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (!node || !node.animate || reduced) {
      anim?.cancel();
      anim = undefined;
      swap();
      return;
    }

    const cs = getComputedStyle(node);
    const curOpacity = Number.isFinite(parseFloat(cs.opacity)) ? parseFloat(cs.opacity) : 1;
    const curTransform = cs.transform === 'none' ? 'translateY(0px)' : cs.transform;

    anim?.cancel();
    const exitAnim = node.animate(
      [
        { opacity: curOpacity, transform: curTransform },
        { opacity: 0, transform: 'translateY(-5px)' },
      ],
      {
        duration: Math.max(35, Math.round(exitMs * Math.max(0.25, curOpacity))),
        easing: 'cubic-bezier(0.32, 0, 0.67, 0)',
        fill: 'forwards',
      },
    );
    anim = exitAnim;

    exitAnim.onfinish = () => {
      if (id !== seq) return;
      swap();
      requestAnimationFrame(() => {
        if (id !== seq) return;
        exitAnim.cancel();
        const enterAnim = node.animate(
          [
            { opacity: 0, transform: 'translateY(7px)' },
            { opacity: 1, transform: 'none' },
          ],
          {
            duration: enterMs,
            easing: getComputedStyle(node).getPropertyValue('--ease-content').trim() || 'cubic-bezier(0.22, 1, 0.36, 1)',
          },
        );
        anim = enterAnim;
        enterAnim.onfinish = () => {
          if (anim === enterAnim) anim = undefined;
        };
      });
    };
  }

  return { run, cancel };
}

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
        [{ opacity: 0, transform: 'translateY(8px)' }, { opacity: 1, transform: 'none' }],
        { duration: milliseconds, easing: style.getPropertyValue('--ease-content').trim() || 'cubic-bezier(0.22, 1, 0.36, 1)' },
      );
    },
    destroy() {
      cancel();
      reduced.removeEventListener('change', cancel);
    },
  };
};

// Smoothly slides a [data-tab-indicator] bar under the active [aria-selected="true"] tab.
export const tabIndicator: Action<HTMLElement, string> = (node) => {
  let initialized = false;

  const sync = () => {
    const indicator = node.querySelector<HTMLElement>('[data-tab-indicator]');
    const active = node.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!indicator || !active) return;
    indicator.style.width = `${active.offsetWidth}px`;
    indicator.style.transform = `translateX(${active.offsetLeft}px)`;
    if (!initialized) {
      // Force layout before enabling transition so initial mount doesn't fly in from x=0
      void indicator.offsetWidth;
      indicator.dataset.ready = '1';
      initialized = true;
    }
  };

  const ro = new ResizeObserver(sync);
  ro.observe(node);
  requestAnimationFrame(sync);

  return {
    update() {
      requestAnimationFrame(sync);
    },
    destroy() {
      ro.disconnect();
    },
  };
};
