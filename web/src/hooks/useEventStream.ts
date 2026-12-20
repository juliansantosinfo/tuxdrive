import { useEffect, useRef } from 'react';
import type { SseEventData } from '../types/api';

export function useEventStream(onEvent: (event: SseEventData) => void, enabled = true): void {
  const handlerRef = useRef(onEvent);
  handlerRef.current = onEvent;

  useEffect(() => {
    if (!enabled || typeof EventSource === 'undefined') return;

    const es = new EventSource('/api/v1/events');

    const handleMessage = (raw: MessageEvent<string>) => {
      if (!raw.data) return;
      try {
        const parsed = JSON.parse(raw.data) as SseEventData;
        if (parsed && parsed.type) {
          handlerRef.current(parsed);
        }
      } catch {
        // Ignore malformed SSE frames
      }
    };

    es.addEventListener('sync_update', handleMessage as EventListener);
    es.onmessage = handleMessage;

    return () => {
      es.removeEventListener('sync_update', handleMessage as EventListener);
      es.close();
    };
  }, [enabled]);
}
