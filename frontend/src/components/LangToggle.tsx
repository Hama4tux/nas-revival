import { Languages } from 'lucide-react';
import { setLang, tr, type Lang } from '../i18n';

/** Switches the UI language; the page reloads because texts are read once at start-up. */
export function LangToggle({ className }: { className?: string }) {
  const l = tr.language;
  return (
    <button type="button" className={className} onClick={() => setLang(l.other as Lang)}
      aria-label={l.switchTo} title={l.switchTo} lang={l.other}>
      <Languages className="h-4 w-4" aria-hidden />
      <span className="text-xs font-semibold">{l.short}</span>
    </button>
  );
}
