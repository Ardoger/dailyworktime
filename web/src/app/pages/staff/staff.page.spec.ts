import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ApiError } from '../../core/api/api-error';
import { CatalogService, Employee, Zone } from '../../core/catalog/catalog.service';
import { LinksService, TelegramLink } from '../../core/links/links.service';
import { StaffPage } from './staff.page';

describe('StaffPage', () => {
  let fixture: ComponentFixture<StaffPage>;
  let el: HTMLElement;
  let catalog: jasmine.SpyObj<CatalogService>;
  let links: jasmine.SpyObj<LinksService>;

  const pendingLink: TelegramLink = {
    id: 9,
    employee_id: 5,
    employee: 'Beto <i>',
    zone: 'Zona 1',
    telegram_user_id: 501,
    status: 'pending',
    requested_at: '2026-12-13T10:00:00Z',
    expires_at: '2026-12-20T10:00:00Z',
    decided_at: null,
  };
  const approvedLink: TelegramLink = {
    ...pendingLink,
    id: 8,
    employee_id: 4,
    employee: 'Ana',
    status: 'approved',
    decided_at: '2026-12-13T11:00:00Z',
  };

  const zones: Zone[] = [{ id: 1, name: 'Zona 1', sort_order: 0, rest_limit: null, active: true }];
  const employees: Employee[] = [
    { id: 4, zone_id: 1, display_name: 'Ana', aliases: ['Anita'], email: '', email_opt_in: false, active: true },
  ];

  async function settle(): Promise<void> {
    await new Promise<void>((resolve) => setTimeout(resolve));
    fixture.detectChanges();
  }

  function type(sel: string, value: string): void {
    const input = el.querySelector<HTMLInputElement>(sel)!;
    input.value = value;
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
  }

  function button(text: string): HTMLButtonElement {
    return Array.from(el.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.trim() === text)!;
  }

  function confirmDeleteButton(): HTMLButtonElement {
    return el.querySelector<HTMLButtonElement>('[role="dialog"] .modal-footer button.btn-primary')!;
  }

  beforeEach(async () => {
    catalog = jasmine.createSpyObj<CatalogService>('CatalogService', [
      'load',
      'createZone',
      'updateZone',
      'createEmployee',
      'updateEmployee',
      'deleteZone',
      'deleteEmployee',
    ]);
    const c = catalog as unknown as Record<string, unknown>;
    c['zones'] = signal(zones);
    c['employees'] = signal(employees);
    catalog.load.and.resolveTo();
    links = jasmine.createSpyObj<LinksService>('LinksService', ['list', 'approve', 'reject', 'revoke']);
    links.list.and.callFake((status) => Promise.resolve(status === 'pending' ? [pendingLink] : [approvedLink]));
    TestBed.configureTestingModule({
      imports: [StaffPage],
      providers: [
        { provide: CatalogService, useValue: catalog },
        { provide: LinksService, useValue: links },
      ],
    });
    fixture = TestBed.createComponent(StaffPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
  });

  it('lists zones and employees and marks who is linked', () => {
    expect(el.querySelector<HTMLInputElement>('input[aria-label="Nombre de Ana"]')?.value).toBe('Ana');
    expect(el.querySelector<HTMLInputElement>('input[aria-label="Alias de Ana"]')?.value).toBe('Anita');
    expect(el.textContent).not.toContain('Próximamente');
    expect(el.querySelector('table[aria-label="Vinculaciones activas"]')?.textContent).toContain('Ana');
  });

  it('lists the pending link requests as text', () => {
    const rows = el.querySelectorAll('table[aria-label="Solicitudes pendientes"] tbody tr');
    expect(rows.length).toBe(1);
    expect(rows[0].textContent).toContain('Beto <i>');
    expect(rows[0].querySelector('i')).toBeNull();
  });

  it('approves a request and reloads the lists', async () => {
    links.approve.and.resolveTo({ ...pendingLink, status: 'approved' });
    links.list.calls.reset();
    button('Aprobar').click();
    await settle();
    expect(links.approve).toHaveBeenCalledWith(9);
    expect(links.list).toHaveBeenCalledWith('pending');
    expect(links.list).toHaveBeenCalledWith('approved');
  });

  it('rejects a request and unlinks a linked person', async () => {
    links.reject.and.resolveTo({ ...pendingLink, status: 'rejected' });
    links.revoke.and.resolveTo({ ...approvedLink, status: 'revoked' });
    button('Rechazar').click();
    await settle();
    expect(links.reject).toHaveBeenCalledWith(9);
    button('Desvincular').click();
    await settle();
    expect(links.revoke).toHaveBeenCalledWith(8);
  });

  it('shows the server error when a decision fails', async () => {
    links.approve.and.rejectWith(new ApiError(409, 'Error 409: la solicitud ya fue resuelta'));
    button('Aprobar').click();
    await settle();
    expect(el.querySelector('.alert-danger')?.textContent).toContain('ya fue resuelta');
  });

  it('adds an employee with its aliases split on commas', async () => {
    catalog.createEmployee.and.resolveTo();
    type('input[aria-label="Nombre del colaborador nuevo"]', 'Beto');
    type('input[aria-label="Alias del colaborador nuevo"]', 'B, Betito ,');
    button('Agregar').click();
    await settle();
    expect(catalog.createEmployee).toHaveBeenCalledWith({
      zone_id: 1,
      display_name: 'Beto',
      aliases: ['B', 'Betito'],
      email: '',
      email_opt_in: false,
      active: true,
    });
  });

  it('keeps the unsaved edits of other rows when one row is saved', async () => {
    const two: Employee[] = [...employees, { ...employees[0], id: 6, display_name: 'Beto', aliases: [] }];
    (catalog as unknown as Record<string, ReturnType<typeof signal<Employee[]>>>)['employees'].set(two);
    fixture = TestBed.createComponent(StaffPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
    catalog.updateEmployee.and.resolveTo();

    type('input[aria-label="Nombre de Ana"]', 'Ana María');
    type('input[aria-label="Alias de Beto"]', 'Bet');
    // Save only Beto: Ana's unsaved name must survive the refresh.
    el.querySelector<HTMLInputElement>('input[aria-label="Alias de Beto"]')!.closest('tr')!.querySelector('button')!.click();
    await settle();
    expect(catalog.updateEmployee).toHaveBeenCalledTimes(1);
    expect(catalog.updateEmployee).toHaveBeenCalledWith(6, jasmine.objectContaining({ aliases: ['Bet'] }));
    expect(el.querySelector<HTMLInputElement>('input[aria-label="Nombre de Ana María"]')?.value).toBe('Ana María');
  });

  it('deactivates an employee and shows the server error when it fails', async () => {
    catalog.updateEmployee.and.rejectWith(new ApiError(400, 'Error 400: el nombre es obligatorio'));
    const box = el.querySelector<HTMLInputElement>('input[aria-label="Activo Ana"]')!;
    box.checked = false;
    box.dispatchEvent(new Event('change'));
    fixture.detectChanges();
    box.closest('tr')!.querySelector('button')!.click();
    await settle();
    expect(catalog.updateEmployee).toHaveBeenCalledWith(4, jasmine.objectContaining({ active: false, aliases: ['Anita'] }));
    expect(el.querySelector('.alert-danger')?.textContent).toContain('el nombre es obligatorio');
  });

  it('confirms deletion and reports a server conflict beside the employee', async () => {
    catalog.deleteEmployee.and.rejectWith(new ApiError(409, 'Error 409: Ana tiene horarios publicados'));
    const row = el.querySelector('input[aria-label="Nombre de Ana"]')!.closest('tr')!;
    row.querySelectorAll('button')[1].click();
    fixture.detectChanges();
    expect(el.querySelector('[role="dialog"]')?.textContent).toContain('¿Eliminar a Ana?');
    expect(el.querySelector('[role="dialog"]')?.textContent).toContain('vinculación activa de Telegram');
    confirmDeleteButton().click();
    await settle();
    expect(el.querySelector('input[aria-label="Nombre de Ana"]')?.closest('tr')?.textContent).toContain('Ana tiene horarios publicados');
    expect(el.querySelector('[role="dialog"]')).toBeNull();
  });

  it('deletes a zone after confirmation', async () => {
    catalog.deleteZone.and.resolveTo();
    const row = el.querySelector('input[aria-label="Nombre de la zona Zona 1"]')!.closest('tr')!;
    row.querySelectorAll('button')[1].click();
    fixture.detectChanges();
    expect(el.querySelector('[role="dialog"]')?.textContent).toContain('Solo se puede si no tiene colaboradores');
    confirmDeleteButton().click();
    await settle();
    expect(catalog.deleteZone).toHaveBeenCalledWith(1);
    expect(el.querySelector('input[aria-label="Nombre de la zona Zona 1"]')).toBeNull();
  });

  it('removes an employee row after successful confirmation', async () => {
    catalog.deleteEmployee.and.resolveTo();
    const row = el.querySelector('input[aria-label="Nombre de Ana"]')!.closest('tr')!;
    row.querySelectorAll('button')[1].click();
    fixture.detectChanges();
    confirmDeleteButton().click();
    await settle();
    expect(catalog.deleteEmployee).toHaveBeenCalledWith(4);
    expect(el.querySelector('input[aria-label="Nombre de Ana"]')).toBeNull();
  });
});
