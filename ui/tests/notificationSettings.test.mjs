import test from 'node:test';
import assert from 'node:assert/strict';
import * as vue from 'vue';
import { box, component, host, modal, settle } from './helpers/componentHarness.mjs';

async function fixture(t) {
  const channels = [
    { channel: 'slack', secret_set: true, enabled: false, revision: 4 },
    { channel: 'discord', secret_set: false, enabled: false, revision: 0 },
    { channel: 'telegram', secret_set: true, enabled: false, revision: 2, chat_id: '-123456' },
    { channel: 'email', secret_set: true, enabled: true, revision: 3, smtp_host: 'smtp.example.test',
      smtp_port: 587, smtp_tls: 'starttls', username: 'sender', from: 'sender@example.test',
      recipients: ['ops@example.test', 'admin@example.test'] },
  ];
  const updates = [];
  const testDeliveries = [];
  const appButton = await component('components/AppButton.vue');
  const notifications = await component('views/SettingsNotifications.vue', {
    '../api/client': { apiClient: {
      getNotificationSettings: async () => ({ channels: structuredClone(channels) }),
      testNotificationChannel: async channel => {
        testDeliveries.push(channel);
        return { simulated: true };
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
  globalThis.window = { innerWidth: 1024, innerHeight: 768, ...events };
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
  return { screen, updates, testDeliveries, byLabel, byID, close, alertStatus, choose };
}

test('notification rows turn alerts on and off without changing saved destinations', async t => {
  const { screen, updates, byLabel, alertStatus, choose } = await fixture(t);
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
  for (const [channel, example] of [
    ['Slack', 'https://hooks.slack.com/services/'],
    ['Discord', 'https://discord.com/api/webhooks/'],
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
