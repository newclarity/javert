import { expect, test } from 'vitest';
import { cnameFor, githubOwner } from './staging-dns';

test('the owner is found in each way to write a repository on GitHub', () => {
  for (const repository of ['git@github.com:Ann/site.git', 'https://github.com/Ann/site', 'https://github.com/Ann/site.git', 'ssh://git@github.com/Ann/site.git', ' https://github.com/Ann/site/ ']) {
    expect(githubOwner(repository)).toBe('Ann');
  }
  for (const repository of ['', 'git@gitlab.com:ann/site.git', 'https://github.com.example.com/ann/site', 'https://example.com/github.com/ann/site', '/tmp/remotes/site.git', 'https://github.com/ann']) {
    expect(githubOwner(repository)).toBeNull();
  }
});

test('the record leads to the owner’s host, without the repository', () => {
  expect(cnameFor('https://staging.example.com/', 'git@github.com:Ann/site.git')).toEqual({ name: 'staging.example.com', target: 'ann.github.io' });
  expect(cnameFor('https://staging.example.com/', 'git@example.org:ann/site.git')).toEqual({ name: 'staging.example.com', target: null });
});

test('there is no record for a name that the host provides, or without a host', () => {
  expect(cnameFor('https://ann.github.io/', 'git@github.com:ann/ann.github.io.git')).toBeNull();
  expect(cnameFor('https://site.pages.dev/', 'git@github.com:ann/site.git')).toBeNull();
  expect(cnameFor('', 'git@github.com:ann/site.git')).toBeNull();
  expect(cnameFor('staging.example.com', 'git@github.com:ann/site.git')).toBeNull();
});
