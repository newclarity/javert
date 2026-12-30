import { render } from 'preact';
import { App, showStuck } from './app';
import { awaitMove, pickUp } from './handover';
import { signIn, takeGiven } from './session';
import './style.css';

const root = document.getElementById('app')!;
const { code, extension, ticket } = takeGiven();
awaitMove(showStuck);
// The text comes first: it must be safe even if signing in fails.
pickUp(extension, ticket)
  .then(() => signIn(code))
  .then(
    () => render(<App />, root),
    (error) => render(<App signInError={error} />, root),
  );
