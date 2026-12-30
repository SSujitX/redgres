# Sidekiq has no setting for a prefix since version 7, so Redis has to refuse its first job.
require "sidekiq"

class Mail
  include Sidekiq::Job
  def perform = nil
end

Sidekiq.configure_client { |config| config.redis = { url: ENV.fetch("REDIS_URL") } }
begin
  Mail.perform_async
  abort "Sidekiq works with a prefix now: say so in the documentation"
rescue RedisClient::PermissionError => e
  abort e.message unless e.message.include?("NOPERM")
end
puts "ok Sidekiq is refused"
puts "done"
