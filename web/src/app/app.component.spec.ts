import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { AppComponent } from './app.component';
import { routes } from './app.routes';

describe('AppComponent', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [provideRouter(routes)] });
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
