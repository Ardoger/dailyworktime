import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ApiError } from '../../core/api/api-error';
import { CatalogService, Employee, Zone } from '../../core/catalog/catalog.service';
import { StaffPage } from './staff.page';

describe('StaffPage', () => {
  let fixture: ComponentFixture<StaffPage>;
  let el: HTMLElement;
  let catalog: jasmine.SpyObj<CatalogService>;

  const zones: Zone[] = [{ id: 1, name: 'Zona 1', sort_order: 0, rest_limit: null, active: true }];
  const employees: Employee[] = [
    { id: 4, zone_id: 1, display_name: 'Ana', aliases: ['Anita'], email: '', email_opt_in: false, active: true },
  ];

  async function settle(): Promise<void> {
    await fixture.whenStable();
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

  beforeEach(async () => {
    catalog = jasmine.createSpyObj<CatalogService>('CatalogService', [
      'load',
      'createZone',
      'updateZone',
      'createEmployee',
      'updateEmployee',
    ]);
    const c = catalog as unknown as Record<string, unknown>;
    c['zones'] = signal(zones);
    c['employees'] = signal(employees);
    catalog.load.and.resolveTo();
    TestBed.configureTestingModule({ imports: [StaffPage], providers: [{ provide: CatalogService, useValue: catalog }] });
    fixture = TestBed.createComponent(StaffPage);
    el = fixture.nativeElement;
    fixture.detectChanges();
    await settle();
  });

  it('lists zones and employees and leaves Telegram for later', () => {
    expect(el.querySelector<HTMLInputElement>('input[aria-label="Nombre de Ana"]')?.value).toBe('Ana');
    expect(el.querySelector<HTMLInputElement>('input[aria-label="Alias de Ana"]')?.value).toBe('Anita');
    expect(el.textContent).toContain('Próximamente');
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
});
