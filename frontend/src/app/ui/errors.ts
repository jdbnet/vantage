import { toast } from '@spartan-ng/brain/sonner';

export function errorMessage(e: unknown, fallback: string): string {
  return e instanceof Error && e.message ? e.message : fallback;
}

export function toastError(e: unknown, fallback: string): void {
  toast.error(errorMessage(e, fallback));
}
