type SMTPPreset = {
  label: string;
  host?: string;
  hostPlaceholder?: string;
  port: number;
  encryption: 'starttls' | 'tls';
  username?: string;
  usernamePlaceholder?: string;
  passwordPlaceholder: string;
  senderHint?: string;
  regions?: { label: string; host: string }[];
};

const sesRegions = [
  ['us-east-1', 'US East (N. Virginia)'],
  ['us-east-2', 'US East (Ohio)'],
  ['us-west-1', 'US West (N. California)'],
  ['us-west-2', 'US West (Oregon)'],
  ['ca-central-1', 'Canada (Central)'],
  ['sa-east-1', 'South America (São Paulo)'],
  ['eu-central-1', 'Europe (Frankfurt)'],
  ['eu-west-1', 'Europe (Ireland)'],
  ['eu-west-2', 'Europe (London)'],
  ['eu-west-3', 'Europe (Paris)'],
  ['eu-north-1', 'Europe (Stockholm)'],
  ['ap-south-1', 'Asia Pacific (Mumbai)'],
  ['ap-northeast-3', 'Asia Pacific (Osaka)'],
  ['ap-northeast-2', 'Asia Pacific (Seoul)'],
  ['ap-southeast-1', 'Asia Pacific (Singapore)'],
  ['ap-southeast-2', 'Asia Pacific (Sydney)'],
  ['ap-northeast-1', 'Asia Pacific (Tokyo)'],
  ['us-gov-west-1', 'AWS GovCloud (US-West)'],
  ['us-gov-east-1', 'AWS GovCloud (US-East)'],
];

const presets = {
  resend: {
    label: 'Resend', host: 'smtp.resend.com', port: 465, encryption: 'tls',
    username: 'resend', passwordPlaceholder: 'Paste your Resend API key',
    senderHint: 'Use an address on a domain you verified in Resend.',
  },
  postmark: {
    label: 'Postmark', host: 'smtp.postmarkapp.com', port: 587, encryption: 'starttls',
    usernamePlaceholder: 'SMTP Token access key', passwordPlaceholder: 'Paste your SMTP Token secret key',
    senderHint: 'Use an address verified as a sender in Postmark.',
  },
  sendgrid: {
    label: 'SendGrid', host: 'smtp.sendgrid.net', port: 587, encryption: 'starttls',
    username: 'apikey', passwordPlaceholder: 'Paste your SendGrid API key',
    senderHint: 'Use a sender identity you verified in SendGrid.',
  },
  gmail: {
    label: 'Gmail (app password)', host: 'smtp.gmail.com', port: 465, encryption: 'tls',
    usernamePlaceholder: 'Enter your email address', passwordPlaceholder: 'Enter your Google app password',
    senderHint: 'Use your Google email address. App passwords require 2-Step Verification.',
  },
  mailgun: {
    label: 'Mailgun', port: 587, encryption: 'starttls',
    usernamePlaceholder: 'Enter your Mailgun SMTP username', passwordPlaceholder: 'Enter your Mailgun SMTP password',
    senderHint: 'Use an address on your Mailgun sending domain.',
    regions: [
      { label: 'United States', host: 'smtp.mailgun.org' },
      { label: 'Europe', host: 'smtp.eu.mailgun.org' },
      { label: 'Australia', host: 'smtp.au.mailgun.org' },
    ],
  },
  elasticemail: {
    label: 'Elastic Email', host: 'smtp.elasticemail.com', port: 2525, encryption: 'starttls',
    usernamePlaceholder: 'Enter your Elastic Email SMTP username', passwordPlaceholder: 'Enter your Elastic Email SMTP password',
    senderHint: 'Use an address on a domain you verified in Elastic Email.',
  },
  brevo: {
    label: 'Brevo', host: 'smtp-relay.brevo.com', port: 587, encryption: 'starttls',
    usernamePlaceholder: 'Enter your Brevo SMTP login', passwordPlaceholder: 'Paste your Brevo SMTP key',
    senderHint: 'Use an address you verified in Brevo.',
  },
  ses: {
    label: 'Amazon SES', port: 587, encryption: 'starttls',
    usernamePlaceholder: 'Enter your SES SMTP username', passwordPlaceholder: 'Enter your SES SMTP password',
    senderHint: 'Use a sender verified in the same AWS region.',
    regions: sesRegions.map(([region, label]) => ({ label: `${label} (${region})`, host: `email-smtp.${region}.amazonaws.com` })),
  },
  smtp2go: {
    label: 'SMTP2GO', host: 'mail.smtp2go.com', port: 587, encryption: 'starttls',
    usernamePlaceholder: 'Enter your SMTP2GO username', passwordPlaceholder: 'Enter your SMTP2GO password',
    senderHint: 'Use an address or domain you verified in SMTP2GO.',
  },
  mailersend: {
    label: 'MailerSend', host: 'smtp.mailersend.net', port: 587, encryption: 'starttls',
    usernamePlaceholder: 'Enter your MailerSend SMTP username', passwordPlaceholder: 'Enter your MailerSend SMTP password',
    senderHint: 'Use an address on your verified MailerSend domain.',
  },
  mailjet: {
    label: 'Mailjet', host: 'in-v3.mailjet.com', port: 465, encryption: 'tls',
    usernamePlaceholder: 'Paste your Mailjet API key', passwordPlaceholder: 'Paste your Mailjet secret key',
    senderHint: 'Use a sender address or domain you verified in Mailjet.',
  },
  zoho: {
    label: 'Zoho Mail', port: 465, encryption: 'tls',
    hostPlaceholder: 'Enter the SMTP host from your Zoho account',
    usernamePlaceholder: 'Enter your Zoho email address', passwordPlaceholder: 'Enter your Zoho SMTP password',
    senderHint: 'Use your Zoho email address or a verified alias.',
  },
  custom: {
    label: 'Custom SMTP', port: 587, encryption: 'starttls',
    passwordPlaceholder: 'Enter your SMTP password',
  },
} satisfies Record<string, SMTPPreset>;

export type SMTPProvider = keyof typeof presets;
export const smtpPresets: Record<SMTPProvider, SMTPPreset> = presets;

export function getSMTPProvider(host: string | undefined): SMTPProvider {
  const hostname = host?.trim().toLowerCase();
  if (!hostname) return 'custom';
  if (/^smtp(?:pro)?\.zoho\.[a-z]+(?:\.[a-z]+)?$/.test(hostname)) return 'zoho';
  return (Object.keys(smtpPresets) as SMTPProvider[]).find(provider => {
    const preset = smtpPresets[provider];
    return preset.host === hostname || preset.regions?.some(region => region.host === hostname);
  }) ?? 'custom';
}
