import { ChangeDetectionStrategy, Component } from '@angular/core';
import { RouterLink, RouterLinkActive } from '@angular/router';

/** The two sections of an employee, always visible at the top: no menu to open. */
@Component({
  selector: 'app-employee-nav',
  imports: [RouterLink, RouterLinkActive],
  template: `
    <nav aria-label="Navegación principal">
      <a routerLink="/sku" routerLinkActive="active" ariaCurrentWhenActive="page">
        <i class="simple-icon-tag" aria-hidden="true"></i> SKU
      </a>
      <a routerLink="/mi-horario" routerLinkActive="active" ariaCurrentWhenActive="page">
        <i class="simple-icon-calendar" aria-hidden="true"></i> Mi horario
      </a>
    </nav>
  `,
  styles: `
    :host {
      position: sticky;
      top: 0;
      z-index: 10;
      display: block;
      background: var(--color-surface);
      border-bottom: 1px solid var(--color-border-light);
      box-shadow: var(--shadow-card);
    }

    nav {
      display: grid;
      grid-template-columns: 1fr 1fr;
      max-width: 34rem;
      margin: 0 auto;
    }

    a {
      display: flex;
      align-items: center;
      justify-content: center;
      gap: 0.5rem;
      min-height: 3rem;
      border-bottom: 3px solid transparent;
      color: var(--color-text-muted);
      font-weight: 600;

      &:hover {
        text-decoration: none;
        color: var(--color-primary);
      }

      &:focus-visible {
        outline-offset: -2px;
      }

      &.active {
        color: var(--color-primary);
        border-bottom-color: var(--color-primary);
      }
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EmployeeNavComponent {}
