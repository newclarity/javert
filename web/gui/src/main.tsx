import { render } from 'preact';
import { App } from './app';
import { signIn, takeCode } from './session';
import './style.css';

const root = document.getElementById('app')!;
const code = takeCode();
signIn(code).then(
  () => render(<App />, root),
  (error) => render(<App signInError={error} />, root),
);
