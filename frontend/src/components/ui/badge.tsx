import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '@/lib/utils';

const badgeVariants = cva(
  'inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 text-[10px] font-medium leading-none transition-colors',
  {
    variants: {
      variant: {
        default: 'border-[var(--border-subtle)] bg-[var(--bg-elevated)] text-[var(--text-secondary)]',
        accent: 'border-[var(--accent)]/30 bg-[var(--accent-soft)] text-[var(--accent-hover)]',
        success: 'border-[var(--success)]/30 bg-[var(--success)]/12 text-[var(--success)]',
        warning: 'border-[var(--warning)]/30 bg-[var(--warning)]/12 text-[var(--warning)]',
        danger: 'border-[var(--danger)]/30 bg-[var(--danger)]/12 text-[var(--danger)]',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  }
);

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />;
}
