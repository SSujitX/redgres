<?php
// The functions of WordPress for its cache, as plug-ins and themes use them.
function check_that( $what, $wanted, $got ) {
	if ( $wanted !== $got ) {
		WP_CLI::error( "$what: " . var_export( $got, true ) . ', and not ' . var_export( $wanted, true ) );
	}
	echo "ok $what\n";
}

/** What Redis has, and not the copy in this program. */
function from_redis( $key, $group ) {
	return wp_cache_get( $key, $group, true );
}

check_that( 'the cache is not the one of WordPress itself', true, wp_using_ext_object_cache() );
wp_cache_set( 'page', array( 'title' => 'hello' ), 'shop', 60 );
check_that( 'an entry', array( 'title' => 'hello' ), from_redis( 'page', 'shop' ) );
check_that( 'only when it is new', array( false, true ), array( wp_cache_add( 'page', 1, 'shop' ), wp_cache_add( 'new', 1, 'shop' ) ) );
check_that( 'replace', true, wp_cache_replace( 'new', 2, 'shop' ) );
wp_cache_set( 'hits', 5, 'shop' );
check_that( 'counters', array( 6, 4 ), array( wp_cache_incr( 'hits', 1, 'shop' ), wp_cache_decr( 'hits', 2, 'shop' ) ) );
wp_cache_set_multiple( array( 'a' => 'x', 'b' => 'y' ), 'shop', 60 );
check_that( 'several at once', array( 'a' => 'x', 'b' => 'y', 'none' => false ), wp_cache_get_multiple( array( 'a', 'b', 'none' ), 'shop', true ) );
check_that( 'delete several', array( 'a' => true, 'b' => true ), wp_cache_delete_multiple( array( 'a', 'b' ), 'shop' ) );
wp_cache_set( 'short', 1, 'shop', 1 );
set_transient( 'news', array( 1, 2 ), 60 );
check_that( 'a transient', array( 1, 2 ), get_transient( 'news' ) );
sleep( 2 );
check_that( 'an expiry', false, from_redis( 'short', 'shop' ) );
wp_cache_set( 'other', 1, 'garden' );
check_that( 'empty one group', true, wp_cache_flush_group( 'shop' ) );
check_that( 'and only that one', array( false, 1 ), array( from_redis( 'page', 'shop' ), (int) from_redis( 'other', 'garden' ) ) );
check_that( 'empty the cache', true, wp_cache_flush() );
check_that( 'it is empty', false, from_redis( 'other', 'garden' ) );
update_option( 'blogname', 'Garden' );
check_that( 'an option', 'Garden', get_option( 'blogname' ) );
