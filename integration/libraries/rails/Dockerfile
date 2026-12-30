FROM ruby:4.0.10-slim@sha256:a8dbaa17068941812c9eeee3cfccf8ee4e46ca862eb70edf12659bc261b49f57
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends build-essential libyaml-dev >/dev/null
WORKDIR /check
COPY Gemfile Gemfile.lock ./
RUN bundle config set --global frozen true && bundle install --jobs 8 --quiet
COPY check.rb sidekiq.rb ./
CMD ["bundle", "exec", "ruby", "check.rb"]
