import { MailTemplateList } from '../components/mail/MailTemplates';

// The panel's customer e-mails as templates (internal/mailtpl, admin/mailtemplates.go).
export function MailTemplates() {
  return <MailTemplateList api="/api/admin/mail-templates" />;
}
