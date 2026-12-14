import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';

import { AppComponent } from './app.component';
import { routes } from './app.routes';

@Component({ template: '<p>vacía</p>' })
class BlankPage {}

describe('AppComponent', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideRouter(routes), provideHttpClient(), provideHttpClientTesting()] });
  });

  it('drops the admin layout on bare routes such as /entrar', async () => {
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        provideRouter([
          { path: 'entrar', component: BlankPage, data: { bare: true } },
          { path: 'inicio', component: BlankPage },
        ]),
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });
    const fixture = TestBed.createComponent(AppComponent);
    const router = TestBed.inject(Router);
    const el: HTMLElement = fixture.nativeElement;

    await router.navigateByUrl('/entrar');
    fixture.detectChanges();
    expect(el.querySelector('app-sidebar')).toBeNull();
    expect(el.querySelector('app-topnav')).toBeNull();
    expect(el.textContent).toContain('vacía');

    await router.navigateByUrl('/inicio');
    fixture.detectChanges();
    expect(el.querySelector('app-sidebar')).not.toBeNull();
    expect(el.querySelector('app-topnav')).not.toBeNull();
    TestBed.inject(HttpTestingController).verify();
  });

  it('creates the app with the admin layout', () => {
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    const el: HTMLElement = fixture.nativeElement;

    expect(fixture.componentInstance).toBeTruthy();
    expect(el.querySelector('app-sidebar')).not.toBeNull();
    expect(el.querySelector('app-topnav')).not.toBeNull();
    expect(el.querySelector('router-outlet')).not.toBeNull();
  });
});
