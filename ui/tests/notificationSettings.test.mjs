import test from 'node:test';
import assert from 'node:assert/strict';
import * as vue from 'vue';
import { box, component, host, modal, settle } from './helpers/componentHarness.mjs';

async function fixture(t, { newTelegram = false } = {}) {
  const channels = [
    { channel: 'slack', secret_set: true, enabled: false, revision: 4 },
    { channel: 'discord', secret_set: false, enabled: false, revision: 0 },
    newTelegram ? { channel: 'telegram', secret_set: false, enabled: false, revision: 0 }
      : { channel: 'telegram', secret_set: true, enabled: false, revision: 2, chat_id: '-123456' },
    { channel: 'email', secret_set: true, enabled: true, revision: 3, smtp_host: 'smtp.example.test',
      smtp_port: 587, smtp_tls: 'starttls', username: 'sender', from: 'sender@example.test',
      recipients: ['ops@example.test', 'admin@example.test'] },
  ];
  const updates = [];
  const testDeliveries = [];
  const telegramChecks = [];
  const appButton = await component('components/AppButton.vue');
  const notifications = await component('views/SettingsNotifications.vue', {
    '../api/client': { apiClient: {
      getNotificationSettings: async () => ({ channels: structuredClone(channels) }),
      testNotificationChannel: async channel => {
        testDeliveries.push(channel);
        return { simulated: true };
      },
      connectTelegram: async (secret, id) => {
        telegramChecks.push({ secret, id });
        if (!id) return { id: 'connection', url: 'https://t.me/demo_bot?start=fluxo_connection' };
        if (telegramChecks.length === 2) return {};
        return { chat_id: '123456789' };
      },
      saveNotificationChannel: async (channel, change) => {
        updates.push({ channel, ...change });
        const current = channels.find(item => item.channel === channel);
        const { secret, ...saved } = change;
        return Object.assign(current, saved, { revision: current.revision + 1, secret_set: current.secret_set || !!secret });
      },
    } },
    '../composables/useToast': { useToast: () => ({ addToast() {} }) },
    '../components/AppButton.vue': appButton,
    '../components/BaseModal.vue': modal,
    '../components/Card.vue': box,
    '../components/ErrorAlert.vue': box,
    '../components/FormGroup.vue': await component('components/FormGroup.vue'),
    '../components/SkeletonLoader.vue': box,
    '../components/TableActionMenu.vue': await component('components/TableActionMenu.vue', { './AppButton.vue': appButton }),
    '../components/PasswordInput.vue': await component('components/PasswordInput.vue', {
      '@heroicons/vue/24/outline': { EyeIcon: box, EyeSlashIcon: box },
    }),
  });
  const oldWindow = globalThis.window;
  const oldDocument = globalThis.document;
  const events = { addEventListener() {}, removeEventListener() {} };
  const listeners = new Map();
  globalThis.window = { innerWidth: 1024, innerHeight: 768,
    addEventListener(type, listener) { listeners.set(type, listener); },
    removeEventListener(type) { listeners.delete(type); },
  };
  globalThis.document = events;
  const screen = host();
  const app = screen.renderer.createApp({
    render: () => vue.h(vue.KeepAlive, null, { default: () => vue.h(notifications) }),
  });
  app.mount(screen.root);
  t.after(() => {
    app.unmount();
    globalThis.window = oldWindow;
    globalThis.document = oldDocument;
  });
  await settle();
  const byLabel = label => screen.find(node => node.props['aria-label'] === label);
  const byID = id => screen.find(node => node.props.id === id);
  const alertStatus = name => {
    const header = screen.find(node => node.type === 'h3' && node.text === name);
    return header.parent.children.find(node => node.type === 'p' && /^Alerts (on|off)$/.test(node.text.trim()))?.text.trim();
  };
  const choose = async (name, label) => {
    const trigger = byLabel(`Manage ${name}`);
    assert.equal(trigger.props.disabled, false);
    trigger.props.onClick({ stopPropagation() {} });
    await settle();
    const item = screen.button(label);
    assert.equal(item.props.role, 'menuitem');
    item.props.onClick();
    await settle();
  };
  const close = async () => {
    screen.find(node => node.props.role === 'dialog').props.onClose();
    await settle();
  };
  const focusWindow = () => listeners.get('focus')?.();
  return { screen, updates, testDeliveries, telegramChecks, byLabel, byID, close, alertStatus, choose, focusWindow };
}

test('notification rows turn alerts on and off without changing saved destinations', async t => {
  const { screen, updates, byLabel, alertStatus, choose } = await fixture(t);
  assert.deepEqual(screen.all().filter(node => node.type === 'h3').map(node => node.text),
    ['Email', 'Telegram', 'Slack', 'Discord']);
  assert.doesNotMatch(screen.text(), /ops@example\.test|admin@example\.test/);
  assert.equal(alertStatus('Discord'), undefined);
  assert.equal(byLabel('Manage Discord'), undefined);
  assert.match(byLabel('Set up Discord').props.class, /\bw-20\b/);
  const manage = byLabel('Manage Telegram');
  assert.equal(manage.children.map(node => node.text).join('').trim(), 'Manage');
  assert.equal(manage.props['aria-haspopup'], 'menu');
  assert.match(manage.parent.props.class, /\bw-20\b/);
  assert.equal(screen.all().filter(node => node.type === 'button').length, 4);
  assert.equal(screen.button('Send test'), undefined);
  assert.equal(alertStatus('Telegram'), 'Alerts off');
  await choose('Telegram', 'Turn on alerts');
  assert.deepEqual(updates[0], {
    channel: 'telegram', enabled: true, revision: 2, chat_id: '-123456',
  });
  assert.equal(alertStatus('Telegram'), 'Alerts on');
  assert.equal(screen.find(node => node.props.role === 'dialog'), undefined);
  assert.equal(alertStatus('Email'), 'Alerts on');
  await choose('Email', 'Turn off alerts');
  assert.deepEqual(updates[1], {
    channel: 'email', enabled: false, revision: 3, smtp_host: 'smtp.example.test',
    smtp_port: 587, smtp_tls: 'starttls', username: 'sender', from: 'sender@example.test',
    recipients: ['ops@example.test', 'admin@example.test'],
  });
  assert.equal(alertStatus('Email'), 'Alerts off');
});

test('notification setup shows webhook examples and reveals only newly entered passwords or tokens', async t => {
  const { byLabel, byID, close, screen, choose } = await fixture(t);
  for (const [channel, example, setupURL] of [
    ['Slack', 'https://hooks.slack.com/services/', 'https://api.slack.com/apps'],
    ['Discord', 'https://discord.com/api/webhooks/', 'https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks'],
  ]) {
    if (channel === 'Slack') {
      await choose(channel, 'Edit settings');
    } else {
      byLabel('Set up Discord').props.onClick();
      await settle();
    }
    const input = byID('notification-secret');
    assert.equal(input.props.type, 'url');
    assert.ok(input.props.placeholder.startsWith(example));
    assert.equal(input.value, '');
    assert.equal(screen.find(node => node.type === 'a' && node.props.href === setupURL).props.target, '_blank');
    assert.equal(screen.find(node => node.props.role === 'switch'), undefined);
    await close();
  }

  for (const [channel, secret] of [
    ['Telegram', 'bot token'],
    ['Email', 'password'],
  ]) {
    await choose(channel, 'Edit settings');
    const input = byID('notification-secret');
    assert.equal(input.props.type, 'password');
    assert.equal(input.value, '');
    byLabel(`Show ${secret}`).props.onClick();
    await settle();
    assert.equal(input.props.type, 'text');
    assert.ok(byLabel(`Hide ${secret}`));
    if (channel === 'Email') {
      const encryption = byID('notification-smtp-tls');
      const port = byID('notification-smtp-port');
      assert.equal(encryption.value, 'starttls');
      assert.equal(port.value, 587);
      encryption.props.onChange({ target: { value: 'tls' } });
      await settle();
      assert.equal(encryption.value, 'tls');
      assert.equal(port.value, 465);
    }
    await close();
  }
});

test('saving a destination leaves alerts off and makes the send test action available', async t => {
  const { screen, updates, testDeliveries, byLabel, byID, alertStatus, choose } = await fixture(t);
  byLabel('Set up Discord').props.onClick();
  await settle();
  const url = 'https://discord.com/api/webhooks/123456789/example';
  byID('notification-secret').props['onUpdate:modelValue'](url);
  await settle();
  screen.find(node => node.type === 'form').props.onSubmit({ preventDefault() {} });
  await settle();
  assert.deepEqual(updates[0], { channel: 'discord', revision: 0, enabled: false, secret: url });
  assert.equal(alertStatus('Discord'), 'Alerts off');
  assert.equal(byLabel('Manage Discord').props.disabled, false);
  await choose('Discord', 'Send test');
  assert.deepEqual(testDeliveries, ['discord']);
});

test('SMTP presets fill connection details and keep addresses editable', async t => {
  const { screen, updates, byID, choose } = await fixture(t);
  await choose('Email', 'Edit settings');
  const provider = byID('notification-smtp-provider');
  const select = (id, value) => byID(id).props.onChange({ target: { value } });
  assert.equal(provider.value, 'custom');
  assert.deepEqual(provider.options.map(option => option.text), [
    'Resend', 'Postmark', 'SendGrid', 'Gmail (app password)', 'Mailgun', 'Elastic Email', 'Brevo',
    'Amazon SES', 'SMTP2GO', 'MailerSend', 'Mailjet', 'Zoho Mail', 'Custom SMTP',
  ]);
  assert.equal(byID('notification-smtp-host').value, 'smtp.example.test');
  assert.equal(byID('notification-secret').props.required, false);

  select('notification-smtp-provider', 'resend');
  await settle();
  assert.equal(byID('notification-smtp-host').value, 'smtp.resend.com');
  assert.equal(byID('notification-smtp-port').value, 465);
  assert.equal(byID('notification-smtp-tls').value, 'tls');
  assert.equal(byID('notification-smtp-username').value, 'resend');
  assert.equal(byID('notification-secret').props.placeholder, 'Paste your Resend API key');
  assert.equal(byID('notification-secret').props.required, true);
  screen.find(node => node.type === 'form').props.onSubmit({ preventDefault() {} });
  await settle();
  assert.equal(updates.length, 0, 'a different SMTP server must require a password');

  select('notification-smtp-provider', 'elasticemail');
  await settle();
  assert.equal(byID('notification-smtp-port').value, 2525);
  select('notification-smtp-tls', 'tls');
  await settle();
  assert.equal(byID('notification-smtp-port').value, 465);

  select('notification-smtp-provider', 'mailgun');
  await settle();
  assert.equal(byID('notification-smtp-host').value, '');
  select('notification-smtp-region', 'smtp.eu.mailgun.org');
  await settle();
  assert.equal(byID('notification-smtp-host').value, 'smtp.eu.mailgun.org');
  assert.equal(byID('notification-email-from').value, 'sender@example.test');
  assert.equal(byID('notification-recipients').value, 'ops@example.test\nadmin@example.test');
  byID('notification-smtp-username').props['onUpdate:modelValue']('postmaster@example.test');
  byID('notification-secret').props['onUpdate:modelValue']('sample SMTP password');
  screen.find(node => node.type === 'form').props.onSubmit({ preventDefault() {} });
  await settle();
  assert.deepEqual(updates[0], {
    channel: 'email', revision: 3, enabled: true, smtp_host: 'smtp.eu.mailgun.org', smtp_port: 587,
    smtp_tls: 'starttls', username: 'postmaster@example.test', secret: 'sample SMTP password',
    from: 'sender@example.test', recipients: ['ops@example.test', 'admin@example.test'],
  });
  await choose('Email', 'Edit settings');
  assert.equal(byID('notification-smtp-provider').value, 'mailgun');
  assert.equal(byID('notification-smtp-region').value, 'smtp.eu.mailgun.org');
  assert.equal(byID('notification-secret').value, '');
  assert.equal(byID('notification-secret').props.required, false);
});

test('clearing email recipients saves the admin email fallback', async t => {
  const { screen, updates, byID, choose } = await fixture(t);
  await choose('Email', 'Edit settings');
  const field = byID('notification-recipients');
  assert.equal(field.props.required, undefined);
  assert.equal(field.props['aria-describedby'], 'notification-recipients-hint');
  assert.match(screen.text(), /Leave blank to use the admin email/);
  field.props['onUpdate:modelValue']('');
  screen.find(node => node.type === 'form').props.onSubmit({ preventDefault() {} });
  await settle();
  assert.deepEqual(updates[0].recipients, []);
  await choose('Email', 'Edit settings');
  assert.equal(byID('notification-recipients').value, '');
});

test('Telegram setup connects a private chat without entering an ID', async t => {
  const { screen, updates, telegramChecks, byLabel, byID, choose, testDeliveries, focusWindow } = await fixture(t, { newTelegram: true });
  byLabel('Set up Telegram').props.onClick();
  await settle();
  assert.equal(byID('notification-chat'), undefined);
  assert.equal(screen.button('Get connection link').props.disabled, true);
  const form = screen.find(node => node.type === 'form');
  const submit = () => form.props.onSubmit({ preventDefault() {} });
  submit();
  assert.equal(updates.length, 0);

  const token = '123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ';
  byID('notification-secret').props['onUpdate:modelValue'](token);
  await settle();
  screen.button('Get connection link').props.onClick();
  await settle();
  const link = screen.find(node => node.type === 'a' && node.props.href?.startsWith('https://t.me/'));
  assert.equal(link.props.href, 'https://t.me/demo_bot?start=fluxo_connection');
  assert.deepEqual(telegramChecks[0], { secret: token, id: undefined });

  const clipboard = [];
  const navigatorDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {
    clipboard: { writeText: async text => clipboard.push(text) },
  } });
  t.after(() => Object.defineProperty(globalThis, 'navigator', navigatorDescriptor));
  screen.button('Copy link').props.onClick();
  await settle();
  assert.deepEqual(clipboard, [link.props.href]);
  assert.ok(screen.button('Copied'));

  link.props.onClick();
  focusWindow();
  await settle();
  assert.ok(screen.find(node => node.props.role === 'status' && node.text.includes('Waiting for you')));
  submit();
  assert.equal(updates.length, 0);

  screen.button('Check connection').props.onClick();
  await settle();
  assert.ok(screen.find(node => node.props.role === 'status' && node.text.includes('Telegram chat connected')));
  submit();
  await settle();
  assert.deepEqual(updates[0], { channel: 'telegram', revision: 0, enabled: false, chat_id: '123456789', secret: token });
  await choose('Telegram', 'Send test');
  assert.deepEqual(testDeliveries, ['telegram']);
});

test('Telegram setup still accepts a manually selected channel', async t => {
  const { screen, updates, telegramChecks, byLabel, byID } = await fixture(t, { newTelegram: true });
  byLabel('Set up Telegram').props.onClick();
  await settle();
  screen.button('Enter a chat manually').props.onClick();
  await settle();
  byID('notification-chat').props['onUpdate:modelValue']('@public_channel');
  byID('notification-secret').props['onUpdate:modelValue']('123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ');
  screen.find(node => node.type === 'form').props.onSubmit({ preventDefault() {} });
  await settle();
  assert.equal(updates[0].chat_id, '@public_channel');
  assert.deepEqual(telegramChecks, []);
});
