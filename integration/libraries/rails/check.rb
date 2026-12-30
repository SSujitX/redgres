# A small Rails program with its cache in Redis, with the namespace that the documentation of Redgres names.
require "action_controller/railtie"
require "action_cable/engine"

class Shop < Rails::Application
  config.load_defaults 8.1
  config.eager_load = false
  config.logger = Logger.new(File::NULL)
  config.secret_key_base = "of the check"
  config.hosts.clear
  config.action_controller.perform_caching = true
  # Rails hides what goes wrong with its cache.
  config.cache_store = :redis_cache_store, { url: ENV.fetch("REDIS_URL"), namespace: ENV.fetch("PREFIX"), error_handler: ->(method:, returning:, exception:) { raise exception } }
  config.session_store :cache_store, key: "_shop", expire_after: 60
end

Shop.initialize!

class PagesController < ActionController::Base
  rate_limit to: 3, within: 1.minute, only: :limited

  def index
    session[:visits] = session.fetch(:visits, 0) + 1
    made = Rails.cache.fetch("made", expires_in: 60) { SecureRandom.hex }
    render inline: "<%= visits %> <%= made %> <% cache('part') do %><%= SecureRandom.hex %><% end %>", locals: { visits: session[:visits], made: }
  end

  def limited = head(:ok)
end

Shop.routes.draw do
  root to: "pages#index"
  get "limited", to: "pages#limited"
end

def expect(what, wanted, got) = wanted == got ? puts("ok #{what}") : abort("#{what}: #{got.inspect}, and not #{wanted.inspect}")

browser = ActionDispatch::Integration::Session.new(Shop)
pages = 3.times.map { browser.get("/") && browser.response.body.split }
expect "a page, a part of it and the session", [%w[1 2 3], 1, 1], [pages.map(&:first), pages.map { it[1] }.uniq.size, pages.map(&:last).uniq.size]
expect "a limit of requests", [200, 200, 200, 429], 4.times.map { browser.get("/limited") }

cache = Rails.cache
cache.write("n", 5, raw: true)
expect "counters", [6, 4], [cache.increment("n"), cache.decrement("n", 2)]
cache.write_multi({ "a" => 1, "b" => 2 }, expires_in: 60)
expect "several at once", { "a" => 1, "b" => 2 }, cache.read_multi("a", "b", "none")
expect "only when it is new", [false, true], [cache.write("a", 9, unless_exist: true), cache.write("c", 9, unless_exist: true)]
cache.write("short", 1, expires_in: 0.1)
sleep 0.3
expect "an expiry", nil, cache.read("short")
expect "fetch with a time for the second one", 3, cache.fetch("race", race_condition_ttl: 5, expires_in: 1) { 3 }
cache.delete_matched("a*")
expect "delete by pattern", [nil, 2], [cache.read("a"), cache.read("b")]
cache.clear
expect "clear takes what is below the namespace", nil, cache.read("b")
cache.write("stays", 1)

# Action Cable listens on a channel of its own that takes no prefix.
Shop.config.action_cable.url = nil
ActionCable.server.config.cable = { "adapter" => "redis", "url" => ENV.fetch("REDIS_URL"), "channel_prefix" => ENV.fetch("PREFIX") }.with_indifferent_access
ActionCable.server.config.logger = Logger.new(File::NULL)
expect "Action Cable can send", 0, ActionCable.server.broadcast("news", "x").to_i
Thread.report_on_exception = false
refused =
  begin
    ActionCable.server.pubsub.subscribe("news", ->(message) { puts message }, -> { puts "listens" })
    sleep 2
  rescue Redis::PermissionError => error # its thread ends the program
    error.message
  end
expect "Action Cable cannot listen", "NOPERM No permissions to access a channel", refused
puts "done"
$stdout.flush
exit!(0)
